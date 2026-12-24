package panorama

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"io"
	"regexp"
	"strings"

	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/resource"
	"github.com/pkg/errors"
)

// layout compiles a layout to its .vxml_c resource, which stores the parsed
// layout tree.
func layout(in input) ([]byte, error) {
	// Parse the tree first, so a malformed layout names its error.
	root, err := parse(in.data)
	if err != nil {
		return nil, errors.Wrap(err, in.file)
	}
	tree, err := kv3.Encode(object("m_AST", object("m_pRoot", root.node())))
	if err != nil {
		return nil, err
	}

	// The data block holds the source's checksum and an empty table.
	data := append(binary.LittleEndian.AppendUint32(nil, in.crc()), 0, 0)
	return layoutCompiler.write([]any{in.absent(), in.present()}, resource.Block{Tag: "DATA", Data: data}, resource.Block{Tag: "LaCo", Data: tree})
}

// element is one parsed layout element.
type element struct {
	// name is the element's name, such as Panel or include.
	name string
	// attributes are the element's attributes in source order.
	attributes []xml.Attr
	// children are the nested elements.
	children []*element
	// text is the body of an inline script.
	text string
	// line is the 1-based line of the element's name.
	line int
	// column is the 1-based column of the element's name.
	column int
}

// parse reads a layout's single root element. Comments, declarations and
// text outside inline scripts are ignored, and HTML entities such as &nbsp;
// are accepted.
func parse(source []byte) (*element, error) {
	// Read elements, keeping the stack of open ones under a holder for the
	// root.
	decoder := xml.NewDecoder(bytes.NewReader(source))
	decoder.Entity = xml.HTMLEntity
	at := position(source)
	holder := &element{}
	stack := []*element{holder}
	for {
		// Read the next token, noting where it starts.
		offset := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}

		// Open or close an element, or keep a script's text.
		top := stack[len(stack)-1]
		switch token := token.(type) {
		case xml.StartElement:
			// The name follows the opening bracket.
			child := &element{name: qualified(token.Name), attributes: token.Attr}
			child.line, child.column = at(offset + 1)
			top.children = append(top.children, child)
			stack = append(stack, child)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if top.name == "script" {
				top.text += string(token)
			}
		}
	}
	if len(holder.children) != 1 {
		return nil, errors.New("A layout has exactly one root element")
	}
	return holder.children[0], nil
}

// qualified returns name as written, with its prefix when it has one.
func qualified(name xml.Name) string {
	if name.Space == "" {
		return name.Local
	}
	return name.Space + ":" + name.Local
}

// position returns a function that gives the 1-based line and column of
// increasing byte offsets in source.
func position(source []byte) func(offset int) (int, int) {
	line, lineStart, counted := 1, 0, 0
	return func(offset int) (int, int) {
		offset = min(offset, len(source))
		for ; counted < offset; counted++ {
			if source[counted] == '\n' {
				line, lineStart = line+1, counted+1
			}
		}
		return line, offset - lineStart + 1
	}
}

// node converts an element to its layout tree node.
func (e *element) node() kv3.Object {
	// Name the node by its element.
	at := []any{e.line, e.column}
	var node kv3.Object
	var children []any
	switch e.name {
	case "include":
		return object("eType", "INCLUDE", "child", reference(e.attribute("src")), "sourceLineColumn", at)
	case "script":
		return object("eType", "SCRIPT_BODY", "name", e.text, "sourceLineColumn", at)
	case "root":
		node, at = object("eType", "ROOT"), []any{}
	case "styles", "scripts", "snippets":
		node = object("eType", strings.ToUpper(e.name))
	case "snippet":
		node = object("eType", "SNIPPET", "name", e.attribute("name"))
	default:
		// A panel holds its attributes before its children.
		node = object("eType", "PANEL", "name", e.name)
		for _, attribute := range e.attributes {
			children = append(children, object("eType", "PANEL_ATTRIBUTE", "name", qualified(attribute.Name), "child", attributeValue(attribute.Value)))
		}
	}

	// A node holds one child as child and several as vecChildren.
	for _, child := range e.children {
		children = append(children, child.node())
	}
	switch len(children) {
	case 0:
	case 1:
		node = append(node, object("child", children[0])...)
	default:
		node = append(node, object("vecChildren", children)...)
	}
	return append(node, object("sourceLineColumn", at)...)
}

// attribute returns the value of the attribute name, or "".
func (e *element) attribute(name string) string {
	for _, attribute := range e.attributes {
		if qualified(attribute.Name) == name {
			return attribute.Value
		}
	}
	return ""
}

// attributeValue converts an attribute's value to its node. An empty value has
// no name.
func attributeValue(value string) kv3.Object {
	switch {
	case value == "":
		return object("eType", "PANEL_ATTRIBUTE_VALUE")
	case strings.HasPrefix(value, "s2r://") || strings.HasPrefix(value, "file://"):
		return reference(value)
	default:
		return object("eType", "PANEL_ATTRIBUTE_VALUE", "name", value)
	}
}

// resourcesPattern matches a file in the layout's own resources.
var resourcesPattern = regexp.MustCompile(`^file://\{resources\}/(.*\.(\w+))$`)

// reference converts an include or attribute path to its compiled reference.
// A file under {resources} is compiled with the layout, so it is named by its
// compiled resource; a video plays from its own file.
func reference(value string) kv3.Object {
	if name, ok := strings.CutPrefix(value, "s2r://"); ok {
		return object("eType", "REFERENCE_COMPILED", "name", name)
	}
	if match := resourcesPattern.FindStringSubmatch(value); match != nil && match[2] != "webm" {
		return object("eType", "REFERENCE_COMPILED", "name", compiledName("panorama/"+match[1]))
	}
	return object("eType", "REFERENCE_PASSTHROUGH", "name", strings.TrimPrefix(value, "file://"))
}
