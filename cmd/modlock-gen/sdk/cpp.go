package sdk

import (
	"embed"
	"fmt"
	"strings"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
)

// templates holds a template for each file the writers write, laid out as the
// file is.
//
//go:embed templates
var templates embed.FS

// cppColumns is the line limit of the repository's clang-format style.
const cppColumns = 100

// WriteCpp returns src/wasm/host_service.gen.h: one interface per part of the
// host, the dispatch of each call by name to its part, and the client that
// delivers events to a mod.
func WriteCpp(s *Schema) ([]byte, error) {
	return render("host_service.h.tmpl", template.FuncMap{"type": cppType, "declare": cppDeclare}, s)
}

// render executes one of templates on data.
func render(name string, funcs template.FuncMap, data any) ([]byte, error) {
	return lang.Render(templates, "templates/"+name, funcs, data)
}

// cppDeclare returns the declaration of m between specifier and end, naming its
// request name, with the parameter on its own line past the line limit.
func cppDeclare(specifier string, m *Method, name, end string) string {
	// Name the request, if there is one.
	parameter := ""
	if !m.Request.IsEmpty() {
		parameter = fmt.Sprintf("const %s& %s", cppType(m.Request), name)
	}

	// Break after the parenthesis when the line is too long.
	head := fmt.Sprintf("  %sstd::expected<%s, std::string> %s(", specifier, cppType(m.Response), m.Name)
	if len(head)+len(parameter)+len(")"+end) > cppColumns {
		head += "\n      "
	}
	return head + parameter + ")" + end
}

// cppType returns the C++ name of a message, qualified by its package's
// namespace relative to the header's, modlock::wasm, or void for an empty one.
func cppType(m *Message) string {
	if m.IsEmpty() {
		return "void"
	}
	namespace := strings.ReplaceAll(m.File.Package, ".", "::") + "::"
	if local, ok := strings.CutPrefix(namespace, "modlock::wasm::"); ok {
		return local + m.Name
	}
	return "::" + namespace + m.Name
}
