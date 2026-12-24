package scriptc

import (
	"bytes"
	"encoding/json"
	"html"
	"strings"

	"github.com/pkg/errors"
)

// jsxImport binds the library's jsx in a lowered file. It joins the file's
// first line, so every line keeps its number. The render helper accepts a
// component with fewer parameters while still checking its declared props.
const jsxImport = "import { jsx as __modlockJsx, type JSX as __ModlockJSX } from 'modlock'; " +
	"function __modlockRender<P, R>(component: (props: P) => R, props: P): R { return component(props); } "

// fragmentType is the type of the library's fragment element, which holds a
// component's elements or a fragment's children.
const fragmentType = `"fragment"`

// startsElement reports whether the angle bracket at pos opens an element or a
// fragment rather than a generic arrow function's type parameters, which TSX
// writes as <T,> or <T extends U>.
func (l *lowerer) startsElement() bool {
	// A fragment opens with <>, and an element with a name.
	rest := l.src[l.pos+1:]
	if len(rest) == 0 {
		return false
	}
	if rest[0] == '>' {
		return true
	}
	if !isWordByte(rest[0]) {
		return false
	}

	// Type parameters follow their first name with a comma or extends.
	name := 0
	for name < len(rest) && isNameByte(rest[name]) {
		name++
	}
	after := bytes.TrimLeft(rest[name:], " \t\r\n")
	return !bytes.HasPrefix(after, []byte(",")) && !bytes.HasPrefix(after, []byte("extends "))
}

// element reads one element or fragment at pos and returns its call, padded
// with the newlines the element spanned beyond the call's own.
func (l *lowerer) element() (string, error) {
	// Read the element.
	start := l.pos
	call, err := l.elementCall()
	if err != nil {
		return "", err
	}
	l.lowered = true

	// Pad the call to the element's lines.
	missing := bytes.Count(l.src[start:l.pos], []byte("\n")) - strings.Count(call, "\n")
	return call + strings.Repeat("\n", max(missing, 0)), nil
}

// elementCall reads one element or fragment at pos and returns its call.
func (l *lowerer) elementCall() (string, error) {
	// Read a fragment's children.
	l.pos++
	if l.has(">") {
		l.pos++
		children, err := l.children("")
		if err != nil {
			return "", err
		}
		return call(fragmentType, props(nil, children), ""), nil
	}

	// Read the element's name and attributes.
	name := l.name()
	if name == "" {
		return "", errors.New("expected an element name")
	}
	attributes, key, closed, err := l.attributes()
	if err != nil {
		return "", errors.Wrapf(err, "<%s>", name)
	}

	// Read its children, unless it closed itself.
	var children []string
	if !closed {
		if children, err = l.children(name); err != nil {
			return "", errors.Wrapf(err, "<%s>", name)
		}
	}

	// Build an intrinsic element, or render a component in a fragment.
	if isIntrinsic(name) {
		return call(jsString(name), elementProps(name, props(attributes, children)), key), nil
	}
	rendered := "__modlockRender(" + name + ", " + props(attributes, children) + ")"
	return call(fragmentType, "{ children: "+rendered+" }", key), nil
}

// attributes reads an element's attributes through the end of its opening
// tag, returning each as an object literal member, its key expression, and
// whether the tag closed itself.
func (l *lowerer) attributes() (members []string, key string, closed bool, err error) {
	for {
		// End at the tag's close.
		l.skipSpace()
		switch {
		case l.pos >= len(l.src):
			return nil, "", false, errors.New("unclosed tag")
		case l.has("/>"):
			l.pos += 2
			return members, key, true, nil
		case l.has(">"):
			l.pos++
			return members, key, false, nil
		}

		// Read a spread attribute.
		if l.has("{") {
			l.pos++
			var spread strings.Builder
			if _, err := l.code(&spread, true); err != nil {
				return nil, "", false, err
			}
			l.pos++
			members = append(members, strings.TrimSpace(spread.String()))
			continue
		}

		// Read a named attribute and its value, true when it has none.
		name := l.name()
		if name == "" {
			return nil, "", false, errors.Errorf("unexpected %q in a tag", l.src[l.pos])
		}
		value := "true"
		l.skipSpace()
		if l.has("=") {
			l.pos++
			l.skipSpace()
			if value, err = l.attributeValue(); err != nil {
				return nil, "", false, errors.Wrap(err, name)
			}
		}
		if name == "key" {
			key = value
			continue
		}
		members = append(members, propertyName(name)+": "+value)
	}
}

// attributeValue reads one attribute's value: a string, an expression
// container or an element.
func (l *lowerer) attributeValue() (string, error) {
	switch {
	case l.has(`"`) || l.has("'"):
		quote := l.src[l.pos]
		end := bytes.IndexByte(l.src[l.pos+1:], quote)
		if end < 0 {
			return "", errors.New("unclosed attribute string")
		}
		value := string(l.src[l.pos+1 : l.pos+1+end])
		l.pos += end + 2
		return jsString(html.UnescapeString(value)), nil
	case l.has("{"):
		l.pos++
		var value strings.Builder
		if _, err := l.code(&value, true); err != nil {
			return "", err
		}
		l.pos++
		return strings.TrimSpace(value.String()), nil
	case l.has("<"):
		return l.element()
	}
	return "", errors.New("expected an attribute value")
}

// children reads an element's children through its closing tag for name,
// empty for a fragment, returning each as an expression.
func (l *lowerer) children(name string) ([]string, error) {
	var children []string
	for l.pos < len(l.src) {
		switch {
		case l.has("</"):
			// End at the closing tag, which must match.
			l.pos += 2
			l.skipSpace()
			closing := l.name()
			l.skipSpace()
			if closing != name || !l.has(">") {
				return nil, errors.Errorf("</%s> closes <%s>", closing, name)
			}
			l.pos++
			return children, nil
		case l.has("<"):
			child, err := l.element()
			if err != nil {
				return nil, err
			}
			children = append(children, child)
		case l.has("{"):
			// Keep an expression container's expression, unless it holds
			// only a comment.
			l.pos++
			var child strings.Builder
			tokens, err := l.code(&child, true)
			if err != nil {
				return nil, err
			}
			l.pos++
			if tokens {
				children = append(children, strings.TrimSpace(child.String()))
			}
		default:
			// Keep text as JSX trims it.
			end := l.pos
			for end < len(l.src) && l.src[end] != '<' && l.src[end] != '{' {
				end++
			}
			text := jsxText(string(l.src[l.pos:end]))
			l.pos = end
			if text != "" {
				children = append(children, jsString(text))
			}
		}
	}
	return nil, errors.New("unclosed element")
}

// name reads an element or attribute name: an identifier, a member
// expression, or a dashed or namespaced name.
func (l *lowerer) name() string {
	start := l.pos
	for l.pos < len(l.src) && isNameByte(l.src[l.pos]) {
		l.pos++
	}
	return string(l.src[start:l.pos])
}

// skipSpace skips the whitespace and comments in a tag, which the call does
// not keep. An unclosed block comment runs to the end of the source, where the
// tag's reader reports the unclosed tag.
func (l *lowerer) skipSpace() {
	for l.pos < len(l.src) {
		switch {
		case isSpace(l.src[l.pos]):
			l.pos++
		case l.has("//") || l.has("/*"):
			var discard strings.Builder
			if l.comment(&discard) != nil {
				l.pos = len(l.src)
			}
		default:
			return
		}
	}
}

// call returns the call to the library's jsx that builds one element.
func call(kind, props, key string) string {
	if key != "" {
		return "__modlockJsx(" + kind + ", " + props + ", " + key + ")"
	}
	return "__modlockJsx(" + kind + ", " + props + ")"
}

// elementProps types an intrinsic element's props as that element's own, as
// the TypeScript compiler does for JSX, so an input's handler takes the value
// the element gives it rather than the unknown value of any input.
func elementProps(name, props string) string {
	return "(" + props + " satisfies __ModlockJSX.IntrinsicElements[" + jsString(name) + "])"
}

// props returns the object literal holding an element's attribute members
// and its children: the only child itself, or an array of several.
func props(members, children []string) string {
	switch {
	case len(children) == 1 && !strings.HasPrefix(children[0], "..."):
		members = append(members, "children: "+children[0])
	case len(children) > 0:
		members = append(members, "children: ["+strings.Join(children, ", ")+"]")
	}
	if len(members) == 0 {
		return "{}"
	}
	return "{ " + strings.Join(members, ", ") + " }"
}

// jsxText returns JSX text as an element holds it: each line trimmed where it
// meets another line, empty lines dropped, and the rest joined by spaces.
func jsxText(raw string) string {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var kept []string
	for i, line := range lines {
		if i > 0 {
			line = strings.TrimLeft(line, " \t")
		}
		if i < len(lines)-1 {
			line = strings.TrimRight(line, " \t")
		}
		if line != "" {
			kept = append(kept, line)
		}
	}
	return html.UnescapeString(strings.Join(kept, " "))
}

// jsString returns s as a JavaScript string literal.
func jsString(s string) string {
	quoted, _ := json.Marshal(s)
	return strings.NewReplacer(`\u0026`, "&", `\u003c`, "<", `\u003e`, ">").Replace(string(quoted))
}

// propertyName returns an attribute name as an object literal key, quoting a
// name that is not an identifier.
func propertyName(name string) string {
	if strings.ContainsAny(name, "-:.") {
		return jsString(name)
	}
	return name
}

// isIntrinsic reports whether an element name is an intrinsic element, which
// JSX writes in lower case, rather than a component.
func isIntrinsic(name string) bool {
	return name[0] >= 'a' && name[0] <= 'z' && !strings.Contains(name, ".")
}

// isNameByte reports whether c may appear in an element or attribute name.
func isNameByte(c byte) bool {
	return isWordByte(c) || c == '-' || c == '.' || c == ':'
}
