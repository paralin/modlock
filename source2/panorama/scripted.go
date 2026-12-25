package panorama

import (
	"strings"
	"unicode"

	"github.com/paralin/modlock/source2/kv3"
)

// maxElementName bounds an element or attribute name Scripted accepts, far
// past any the game has.
const maxElementName = 256

// Scripted reports whether a compiled .vxml_c layout loads a script, holds one
// inline or handles an event. A layout it cannot read counts as scripted, and
// so does one that needs more memory than limit has left. It visits each node
// once, and a caller that checks several layouts passes one limit to them all.
func Scripted(compiled []byte, limit *kv3.Limit) bool {
	root, err := layoutRoot(compiled, limit)
	return err != nil || nodeScripted(root)
}

// nodeScripted reports whether a layout node or one below it runs code.
func nodeScripted(node map[string]any) bool {
	// Judge the node by its kind, and a panel by its element's name too.
	children := nested(node)
	kind, _ := node["eType"].(string)
	switch kind {
	case "INCLUDE":
		return false
	case "PANEL":
		name, ok := localName(node["name"])
		if !ok || strings.EqualFold(name, "script") || strings.EqualFold(name, "scripts") {
			return true
		}
	case "SCRIPTS":
		// Anything inside loads a script.
		for _, child := range children {
			if child["eType"] != "PANEL_ATTRIBUTE" {
				return true
			}
		}
	case "ROOT", "STYLES", "SNIPPETS", "SNIPPET":
	default:
		return true
	}

	// An attribute named on<event> handles the event; the rest are nodes.
	for _, child := range children {
		if child["eType"] != "PANEL_ATTRIBUTE" {
			if nodeScripted(child) {
				return true
			}
			continue
		}
		name, ok := localName(child["name"])
		if !ok || len(name) > 2 && strings.EqualFold(name[:2], "on") {
			return true
		}
	}
	return false
}

// localName returns an element or attribute name without its prefix, and
// whether it is a plain name, which cannot stand for more than itself in a
// layout's source.
func localName(value any) (string, bool) {
	// Refuse a name with a character XML gives a meaning, such as a space.
	name, _ := value.(string)
	if len(name) > maxElementName {
		return "", false
	}
	for _, c := range name {
		if !unicode.IsLetter(c) && !unicode.IsDigit(c) && !strings.ContainsRune("_-.:", c) {
			return "", false
		}
	}

	// The name follows its prefix.
	name = name[strings.LastIndex(name, ":")+1:]
	return name, name != ""
}
