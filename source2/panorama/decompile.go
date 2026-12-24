package panorama

import (
	"strings"

	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/resource"
	"github.com/pkg/errors"
)

// Source returns the source path of a compiled Panorama resource path, such
// as panorama/layout/hud.xml for panorama/layout/hud.vxml_c, and whether
// DecompileFile prints that kind of resource. It inverts Compiled.
func Source(compiled string) (string, bool) {
	for _, ext := range []string{"xml", "js", "css"} {
		if base, ok := strings.CutSuffix(compiled, ".v"+ext+"_c"); ok {
			return base + "." + ext, true
		}
	}
	return "", false
}

// DecompileFile prints the compiled resource at path as the source Compile
// builds it from: a layout as XML, a style sheet as CSS and a script as its
// stored text.
func DecompileFile(path string, compiled []byte) ([]byte, error) {
	decompile := Decompile
	switch {
	case strings.HasSuffix(path, ".vjs_c"):
		return resource.ReadBlock(compiled, "DATA")
	case strings.HasSuffix(path, ".vcss_c"):
		decompile = DecompileStyle
	}
	text, err := decompile(compiled)
	return []byte(text), err
}

// Decompile prints a compiled .vxml_c layout as XML that Compile builds back
// to the same tree, apart from source positions. A layout is the only
// Panorama resource that needs it; a compiled script's DATA block is its
// source.
func Decompile(compiled []byte) (string, error) {
	// Read the layout tree.
	tree, err := resource.ReadBlock(compiled, "LaCo")
	if err != nil {
		return "", err
	}
	value, err := kv3.Decode(tree)
	if err != nil {
		return "", err
	}
	root := member(member(value, "m_AST"), "m_pRoot")
	if root == nil {
		return "", errors.New("The layout tree has no root")
	}

	// Print from the root.
	var out strings.Builder
	if err := printNode(&out, root, ""); err != nil {
		return "", err
	}
	return out.String(), nil
}

// member returns a member of a decoded object as an object, or nil.
func member(value any, key string) map[string]any {
	outer, _ := value.(map[string]any)
	inner, _ := outer[key].(map[string]any)
	return inner
}

// printNode writes a node with its attributes, then its children indented.
func printNode(out *strings.Builder, node map[string]any, indent string) error {
	// Name the element by the node.
	kind, _ := node["eType"].(string)
	name, _ := node["name"].(string)
	tag, attributes := strings.ToLower(kind), ""
	switch kind {
	case "INCLUDE":
		out.WriteString(indent + "<include" + attribute("src", target(node)) + " />\n")
		return nil
	case "SCRIPT_BODY":
		out.WriteString(indent + "<script><![CDATA[" + name + "]]></script>\n")
		return nil
	case "PANEL":
		tag = name
	case "SNIPPET":
		attributes = attribute("name", name)
	case "ROOT", "STYLES", "SCRIPTS", "SNIPPETS":
	default:
		return errors.Errorf("Unknown layout node %q", kind)
	}

	// Split the attributes from the child nodes.
	children := kv3.List(node["vecChildren"])
	if child := node["child"]; child != nil {
		children = append([]any{child}, children...)
	}
	var nested []map[string]any
	for _, child := range children {
		child, _ := child.(map[string]any)
		switch {
		case child == nil:
		case child["eType"] == "PANEL_ATTRIBUTE":
			name, _ := child["name"].(string)
			attributes += attribute(name, target(child))
		default:
			nested = append(nested, child)
		}
	}

	// Print an empty element closed, or its children between its tags.
	if len(nested) == 0 {
		out.WriteString(indent + "<" + tag + attributes + " />\n")
		return nil
	}
	out.WriteString(indent + "<" + tag + attributes + ">\n")
	for _, child := range nested {
		if err := printNode(out, child, indent+"\t"); err != nil {
			return err
		}
	}
	out.WriteString(indent + "</" + tag + ">\n")
	return nil
}

// target returns the text the value an include or attribute node holds was
// compiled from.
func target(node map[string]any) string {
	value := member(node, "child")
	name, _ := value["name"].(string)
	switch value["eType"] {
	case "REFERENCE_COMPILED":
		return "s2r://" + name
	case "REFERENCE_PASSTHROUGH":
		return "file://" + name
	default:
		return name
	}
}

// escaper writes the characters XML reserves as character references.
var escaper = strings.NewReplacer("&", "&#38;", "<", "&#60;", ">", "&#62;", `"`, "&#34;", "'", "&#39;")

// attribute prints an attribute after a space.
func attribute(name, value string) string { return " " + name + `="` + escaper.Replace(value) + `"` }
