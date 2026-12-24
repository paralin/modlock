package panorama

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strings"

	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/resource"
	"github.com/pkg/errors"
)

// style compiles a style sheet to its .vcss_c resource: the minified text
// with each url() rewritten to the compiled resource the game loads, a table
// of the images it names, and a source map from the text back to the sheet's
// lines. read returns a compiled resource by its path, such as
// panorama/images/x_png.vtex_c, from the mod's files or the game's; nil reads
// none.
func style(in input, read func(name string) ([]byte, error)) ([]byte, error) {
	// Minify the sheet, collecting the images it names.
	m := &minifier{source: string(in.data), position: position(in.data), listed: map[string]bool{}}
	if err := m.block(0); err != nil {
		return nil, errors.Wrap(err, in.file)
	}

	// List each image the sheet names. An image read cannot find or parse,
	// such as a stock image when no game is installed, gets no entry: the game
	// then sizes it from the texture when it loads, as it does an image a
	// Modlock layout names. A guessed entry would be worse, since the game
	// keeps the first size a sheet gives an image for every panel that draws
	// it.
	var table []byte
	var count uint16
	for _, name := range m.images {
		if read == nil {
			break
		}
		compiled, err := read(name + "_c")
		if err != nil {
			continue
		}
		entry, err := describeImage(name, compiled)
		if err != nil {
			continue
		}
		table = append(append(table, name...), 0)
		table = binary.LittleEndian.AppendUint16(table, entry.width)
		table = binary.LittleEndian.AppendUint16(table, entry.height)
		table = binary.LittleEndian.AppendUint32(table, entry.crc)
		count++
	}

	// The data block holds the source's checksum, the table, then the text.
	data := binary.LittleEndian.AppendUint32(nil, in.crc())
	data = binary.LittleEndian.AppendUint16(data, count)
	data = slices.Concat(data, table, m.text)

	// The source map is null for a sheet without rules.
	var spans any
	if len(m.spans) != 0 {
		spans = m.spans
	}
	sourceMap, err := kv3.Encode(object("DBITSLC", spans))
	if err != nil {
		return nil, err
	}
	return styleCompiler.write([]any{in.present(), in.absent()}, resource.Block{Tag: "DATA", Data: data}, resource.Block{Tag: "SrMa", Data: sourceMap})
}

// minifier rewrites a sheet as Valve's resource compiler writes it: without
// comments or the whitespace between its rules and declarations, with other
// whitespace outside strings collapsed to one space, and with each url()
// naming the compiled resource. A rule or declaration keeps its text
// otherwise, so the game reads what the author wrote.
type minifier struct {
	// source is the sheet.
	source string
	// at is the offset of the next byte to read.
	at int
	// position gives the line and column of increasing offsets in source.
	position func(offset int) (int, int)
	// text is the minified sheet.
	text []byte
	// images are the images the sheet's url()s name, without the s2r://
	// scheme, in order of first use.
	images []string
	// listed holds each image in images.
	listed map[string]bool
	// spans hold the offset in text, the 1-based line and the 0-based column
	// in the source of each selector and declaration.
	spans []any
}

// fail returns an error at the line of the next byte to read.
func (m *minifier) fail(message string) error {
	line, _ := m.position(m.at)
	return lineError(line, errors.New(message))
}

// lineError names the line of the source an error is on.
func lineError(line int, err error) error { return errors.Errorf("line %d: %s", line, err) }

// atSpace reports whether whitespace or a comment comes next.
func (m *minifier) atSpace() bool {
	rest := m.source[m.at:]
	return rest != "" && strings.IndexByte(" \t\n\r\f", rest[0]) >= 0 || strings.HasPrefix(rest, "/*")
}

// skipSpace moves past whitespace and comments.
func (m *minifier) skipSpace() error {
	for m.atSpace() {
		if m.source[m.at] != '/' {
			m.at++
			continue
		}
		comment, _, closed := strings.Cut(m.source[m.at+2:], "*/")
		if !closed {
			return m.fail("the comment is not closed")
		}
		m.at += len(comment) + 4
	}
	return nil
}

// block reads rules and declarations up to the end of the sheet at depth 0,
// or up to the closing brace of a block, which it leaves to the caller.
func (m *minifier) block(depth int) error {
	for {
		// Stop where the block or the sheet ends.
		if err := m.skipSpace(); err != nil {
			return err
		}
		ended := m.at == len(m.source)
		switch {
		case ended && depth != 0:
			return m.fail("a block is not closed with }")
		case ended:
			return nil
		case m.source[m.at] == '}' && depth == 0:
			return m.fail("} closes no block")
		case m.source[m.at] == '}':
			return nil
		}

		// Read one item up to the brace or semicolon that ends it.
		line, column := m.position(m.at)
		item, end, err := m.item()
		if err != nil {
			return err
		}
		m.spans = append(m.spans, []any{len(m.text), line, column - 1})

		// Write a rule with its block, or a declaration.
		if end == '{' {
			m.text = append(append(m.text, selector(item)...), '{')
			m.at++
			if err := m.block(depth + 1); err != nil {
				return err
			}
			m.text = append(m.text, '}')
			m.at++
			continue
		}
		if depth == 0 && !strings.HasPrefix(item, "@") {
			return lineError(line, errors.Errorf("%q is outside a rule", item))
		}
		if err := m.declaration(item); err != nil {
			return lineError(line, err)
		}
		if end == ';' {
			m.at++
		}
	}
}

// item reads the text up to the next {, ; or } outside strings, with
// comments removed and whitespace collapsed, and returns it with the byte that
// ends it, which it does not consume, or 0 at the end of the sheet. It starts
// at the item's first byte.
func (m *minifier) item() (string, byte, error) {
	var out []byte
	space := false
	for m.at < len(m.source) {
		// Collapse whitespace into a space before what follows it.
		if m.atSpace() {
			if err := m.skipSpace(); err != nil {
				return "", 0, err
			}
			space = true
			continue
		}

		// Space before a semicolon stays, as Valve's compiler keeps it.
		c := m.source[m.at]
		if space && c != '{' && c != '}' {
			out = append(out, ' ')
		}
		space = false
		if c == '{' || c == ';' || c == '}' {
			return string(out), c, nil
		}

		// A string keeps its text.
		end := m.at + 1
		if c == '"' || c == '\'' {
			for end < len(m.source) && m.source[end] != c && m.source[end] != '\n' {
				if m.source[end] == '\\' {
					end++
				}
				end++
			}
			if end >= len(m.source) || m.source[end] != c {
				return "", 0, m.fail("the string is not closed")
			}
			end++
		}
		out = append(out, m.source[m.at:end]...)
		m.at = end
	}
	return string(out), 0, nil
}

// selector returns a rule's selector without the spaces around the commas of
// a selector list.
func selector(text string) string {
	parts := strings.Split(text, ",")
	for i, part := range parts {
		parts[i] = strings.TrimSpace(part)
	}
	return strings.Join(parts, ",")
}

// declaration writes a declaration or @import, with each url() rewritten to
// the compiled resource the game loads, and lists each image it names.
func (m *minifier) declaration(text string) error {
	for {
		// Copy up to the next url(), or to the end.
		before, rest, found := strings.Cut(text, "url(")
		m.text = append(m.text, before...)
		if !found {
			m.text = append(m.text, ';')
			return nil
		}

		// Rewrite it.
		target, after, closed := strings.Cut(rest, ")")
		if !closed {
			return errors.New("url( is not closed")
		}
		compiled, err := compiledURL(strings.Trim(strings.TrimSpace(target), `"'`))
		if err != nil {
			return err
		}
		m.text = append(m.text, `url("`+compiled+`")`...)
		if name, ok := strings.CutPrefix(compiled, "s2r://"); ok && isImage(name) && !m.listed[name] {
			m.listed[name] = true
			m.images = append(m.images, name)
		}
		text = after
	}
}

// compiledURL returns the URL the game loads for a sheet's url(): a compiled
// resource as s2r://, or another panel as panel://. A source file under
// {images} or {resources} names the resource it compiles to, as an image
// file://{images}/icons/x.png names s2r://panorama/images/icons/x_png.vtex. A
// sheet reads only the game's files, never the network or the disk.
func compiledURL(target string) (string, error) {
	// Refuse a path that climbs out of the game's files.
	scheme, rest, _ := strings.Cut(target, "://")
	if slices.Contains(strings.Split(rest, "/"), "..") {
		return "", errors.Errorf("%s leaves the game's files", target)
	}

	// Name the compiled resource.
	switch scheme {
	case "s2r", "panel":
		return target, nil
	case "file":
		if name, ok := strings.CutPrefix(rest, "{images}/"); ok {
			return "s2r://" + compiledName("panorama/images/"+name), nil
		}
		if name, ok := strings.CutPrefix(rest, "{resources}/"); ok {
			return "s2r://" + compiledName("panorama/"+name), nil
		}
		return "", errors.Errorf("%s is outside {images} and {resources}", target)
	default:
		return "", errors.Errorf("%s is not a game file; use s2r://, file://{images}/ or file://{resources}/", target)
	}
}

// DecompileStyle prints a compiled .vcss_c style sheet with one declaration
// per line, which Compile builds back to the same text.
func DecompileStyle(compiled []byte) (string, error) {
	// Skip the checksum and the table of images, each a name and 8 bytes.
	data, err := resource.ReadBlock(compiled, "DATA")
	if err != nil {
		return "", err
	}
	if len(data) < 6 {
		return "", errors.New("The style sheet's data block is too short")
	}
	text := data[6:]
	for range binary.LittleEndian.Uint16(data[4:]) {
		_, entry, ok := bytes.Cut(text, []byte{0})
		if !ok || len(entry) < 8 {
			return "", errors.New("The style sheet's image table is cut short")
		}
		text = entry[8:]
	}

	// Break the text after each brace and semicolon outside strings, and
	// indent what starts a line.
	var out strings.Builder
	depth, fresh := 0, true
	for len(text) != 0 {
		// Take a whole string or one byte.
		size := 1
		if text[0] == '"' || text[0] == '\'' {
			size = 2 + bytes.IndexByte(text[1:], text[0])
			if size == 1 {
				size = len(text)
			}
		}
		piece := text[:size]
		text = text[size:]

		// Write it where it belongs.
		switch piece[0] {
		case '{':
			out.WriteString("\n" + strings.Repeat("\t", depth) + "{\n")
			depth, fresh = depth+1, true
		case ';':
			out.WriteString(";\n")
			fresh = true
		case '}':
			depth, fresh = max(depth-1, 0), true
			out.WriteString(strings.Repeat("\t", depth) + "}\n")
			if depth == 0 {
				out.WriteString("\n")
			}
		default:
			if fresh {
				out.WriteString(strings.Repeat("\t", depth))
			}
			out.Write(piece)
			fresh = false
		}
	}
	return out.String(), nil
}
