package lang

import (
	"bytes"
	"io/fs"
	"maps"
	"path"
	"strings"
	"text/template"

	"github.com/pkg/errors"
)

// Render executes the template file at name in files on data. Beside funcs, a
// template calls render, which executes a named template to a string, so a file
// can write its imports above the body that names them, and the naming and
// comment functions of this package.
func Render(files fs.FS, name string, funcs template.FuncMap, data any) ([]byte, error) {
	// Join the caller's functions with the package's.
	t := template.New(path.Base(name))
	all := template.FuncMap{
		"render": func(name string, data any) (string, error) {
			var out strings.Builder
			err := t.ExecuteTemplate(&out, name, data)
			return out.String(), err
		},
		"camel": Camel, "lower": LowerCamel, "snake": Snake, "article": Article,
		"comment": Comment, "jsdoc": JSDoc, "docstring": Docstring, "sentence": Sentence, "wrap": Wrap,
		"join": strings.Join, "quote": Quote,
	}
	maps.Copy(all, funcs)

	// Parse the file and execute it.
	if _, err := t.Funcs(all).ParseFS(files, name); err != nil {
		return nil, errors.Wrap(err, "parse template")
	}
	var out bytes.Buffer
	if err := t.Execute(&out, data); err != nil {
		return nil, errors.Wrap(err, "execute template")
	}
	return out.Bytes(), nil
}
