// Package panorama compiles Panorama layouts, scripts, style sheets and images
// into the resources the game loads, without Valve's resource compiler, and
// decompiles layouts back to XML and style sheets back to CSS. The output
// follows what the resource compiler writes, so the game reads it the same way
// on every platform.
package panorama

import (
	"hash/crc32"
	"path"
	"strings"

	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/resource"
	"github.com/pkg/errors"
)

// Compiled returns the path of the resource the game loads for a source
// path, such as panorama/layout/hud.vxml_c for panorama/layout/hud.xml, and
// whether Compile builds that kind of source.
func Compiled(source string) (string, bool) {
	switch path.Ext(source) {
	case ".xml", ".js", ".css", ".svg", ".png":
		return compiledName(source) + "_c", true
	default:
		return "", false
	}
}

// compiledName returns the name the game gives the resource a Panorama source
// compiles to, without the _c every compiled file ends with: a layout x.xml
// to x.vxml, a script x.js to x.vjs, a sheet x.css to x.vcss, a vector image
// x.svg to x.vsvg, and a raster image x.png to x_png.vtex. Any other name is
// kept.
func compiledName(name string) string {
	stored := path.Ext(name)
	base, ext := strings.TrimSuffix(name, stored), strings.ToLower(stored)
	switch ext {
	case ".xml", ".js", ".css", ".svg":
		return base + ".v" + ext[1:]
	case ".png", ".jpg", ".jpeg", ".tga", ".psd":
		return base + "_" + ext[1:] + ".vtex"
	default:
		return name
	}
}

// Compile builds the source at file, such as panorama/layout/hud.xml,
// panorama/scripts/hud.js or panorama/styles/hud.css inside the addon named
// addon, into its compiled resource. A layout is parsed into the tree the game
// reads, a style sheet is minified with its paths rewritten, a script and a
// vector image are stored as they are, and a PNG becomes a texture. read
// returns a compiled resource by its path, such as
// panorama/images/x_png.vtex_c, so a sheet records the size of each image it
// names; a nil read records none, which the game accepts.
func Compile(addon, file string, source []byte, read func(name string) ([]byte, error)) ([]byte, error) {
	in := input{addon: addon, file: file, data: source}
	switch path.Ext(file) {
	case ".xml":
		return layout(in)
	case ".js":
		return scriptCompiler.write([]any{in.present(), in.absent()}, resource.Block{Tag: "DATA", Data: source})
	case ".css":
		return style(in, read)
	case ".svg":
		return vectorImage(in)
	case ".png":
		return rasterImage(in)
	default:
		return nil, errors.Errorf("%s is not a Panorama layout, script, style sheet, .svg or .png", file)
	}
}

// input is a source file to compile.
type input struct {
	// addon is the name of the addon the file belongs to.
	addon string
	// file is the source's path in the addon.
	file string
	// data is the source.
	data []byte
}

// crc returns the checksum of the source.
func (in input) crc() uint32 { return crc32.ChecksumIEEE(in.data) }

// present is the source in an edit record.
func (in input) present() kv3.Object { return dependency(in.addon, in.file, in.crc(), true) }

// absent is the compiled file, which the resource compiler lists as a missing
// input of a layout, script or sheet.
func (in input) absent() kv3.Object { return dependency(in.addon, compiledName(in.file), 0, false) }

// dependency is one input file in a resource's edit record.
func dependency(addon, file string, crc uint32, exists bool) kv3.Object {
	return object(
		"m_RelativeFilename", file,
		"m_SearchPath", "citadel_addons/"+addon,
		"m_nFileCRC", crc,
		"m_bOptional", !exists,
		"m_bFileExists", exists,
		"m_bIsGameFile", false,
	)
}

// compiler is one of the resource compiler's own compilers, as the resources
// it builds name it.
type compiler struct {
	// id is the compiler's identifier.
	id string
	// name describes the compiler's version in an edit record.
	name string
	// version is the compiler's version.
	version int
	// format is the type version of the resources it writes.
	format uint16
}

// The compilers of Panorama's sources.
var (
	layoutCompiler = compiler{"CompilePanorama", "Panorama Layout Compiler Version", 14, 3}
	styleCompiler  = compiler{"CompilePanorama", "Panorama Style Compiler Version", 11, 3}
	scriptCompiler = compiler{"CompileJavaScript", "JavaScript Compiler Version", 4, 4}
	vectorCompiler = compiler{"CompileVectorGraphic", "Vector Graphic Version", 2, 2}
	imageCompiler  = compiler{"CompileTexture", "Texture Compiler Version Image", 1, 1}
)

// write encodes a resource of the blocks after the record of its inputs.
func (c compiler) write(inputs []any, blocks ...resource.Block) ([]byte, error) {
	record, err := c.record(inputs)
	if err != nil {
		return nil, err
	}
	return resource.Write(c.format, append([]resource.Block{record}, blocks...))
}

// record encodes the edit record, the RED2 block that lists what the compiler
// built a resource from.
func (c compiler) record(inputs []any) (resource.Block, error) {
	special := func(text string, fingerprint int) kv3.Object {
		return object("m_String", text, "m_CompilerIdentifier", c.id, "m_nFingerprint", fingerprint, "m_nUserData", 0)
	}
	data, err := kv3.Encode(object(
		"m_InputDependencies", inputs,
		"m_AdditionalInputDependencies", []any{},
		"m_ArgumentDependencies", []any{object(
			"m_ParameterName", "___OverrideInputData___",
			"m_ParameterType", "BinaryBlobArg",
			"m_nFingerprint", 0,
			"m_nFingerprintDefault", 0,
		)},
		"m_SpecialDependencies", []any{special(c.name, c.version), special("Panorama Preprocessor Presence/Version", 0)},
		"m_SpecialInputDependencies", []any{},
		"m_AdditionalRelatedFiles", []any{},
		"m_ChildResourceList", []any{},
		"m_WeakReferenceList", []any{},
		"m_SearchableUserData", object("IsChildResource", 0),
		"m_SubassetReferences", nil,
		"m_SubassetDefinitions", nil,
	))
	return resource.Block{Tag: "RED2", Data: data}, err
}

// object returns the ordered object of alternating keys and values.
func object(pairs ...any) kv3.Object {
	out := make(kv3.Object, 0, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, kv3.Member{Key: pairs[i].(string), Value: pairs[i+1]})
	}
	return out
}
