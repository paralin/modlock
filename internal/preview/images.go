package preview

import (
	"bytes"
	"encoding/json"
	"image/png"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/paralin/modlock/check"
	"github.com/paralin/modlock/source2/panorama"
	"github.com/paralin/modlock/source2/resource"
	"github.com/paralin/modlock/source2/texture"
)

// imagesDir is where a content addon and the game's archive keep images.
const imagesDir = check.ContentDir + "/images"

// image answers with the image that name, the path under panorama/images of
// its source or its resource, names: a texture as a PNG and a vector image as
// SVG. The mod's own images come before the game's, and a path that starts with
// the mod's slug reads its addon.
func (p *Page) image(w http.ResponseWriter, name string) {
	// Name the compiled image.
	compiled, ok := compiledImage(name)
	if !ok || !fs.ValidPath(compiled) {
		http.NotFound(w, nil)
		return
	}

	// Read the mod's, or else the game's. The browser keeps neither, so a file
	// the mod adds at a game image's path shows at once.
	data, err := p.builtImage(compiled)
	if err != nil {
		if data, err = p.game.read(path.Join(imagesDir, compiled)); err != nil {
			http.Error(w, "no image "+name, http.StatusNotFound)
			return
		}
	}

	// Answer with a vector image's source.
	if strings.HasSuffix(compiled, ".vsvg_c") {
		source, err := resource.ReadBlock(data, "DATA")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = w.Write(vectorSource(source))
		return
	}

	// Answer with a texture's top mip.
	picture, err := decodeTexture(data)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(picture)
}

// vectorSource returns the SVG in a compiled vector image's data, which follows
// its length. The game scales one to its panel's shape, which a browser does
// only for an image that says it may.
func vectorSource(data []byte) []byte {
	if start := bytes.Index(data, []byte("<svg")); start >= 0 {
		data = data[start:]
	}
	if bytes.Contains(data, []byte("preserveAspectRatio")) {
		return data
	}
	return bytes.Replace(data, []byte("<svg"), []byte(`<svg preserveAspectRatio="none"`), 1)
}

// compiledImage returns the compiled name of an image named by its source,
// such as hud/icon.png, or by its resource, such as hud/icon_png.vtex, and
// whether it is an image's name.
func compiledImage(name string) (string, bool) {
	ext := path.Ext(name)
	switch ext {
	case ".vtex", ".vsvg":
		return name + "_c", true
	case ".svg":
		return strings.TrimSuffix(name, ext) + ".vsvg_c", true
	case ".png", ".psd", ".tga", ".jpg":
		return strings.TrimSuffix(name, ext) + "_" + ext[1:] + ".vtex_c", true
	default:
		return "", false
	}
}

// builtImage reads a compiled image from the mod's build, by its whole addon
// name or by the slug that starts it.
func (p *Page) builtImage(compiled string) ([]byte, error) {
	data, err := fs.ReadFile(p.built, path.Join(imagesDir, compiled))
	if err == nil {
		return data, nil
	}
	mod, file, _ := strings.Cut(compiled, "/")
	addons, _ := fs.ReadDir(p.built, imagesDir)
	for _, addon := range addons {
		if slug, _ := check.AddonSlug(addon.Name()); addon.IsDir() && slug == mod {
			return fs.ReadFile(p.built, path.Join(imagesDir, addon.Name(), file))
		}
	}
	return nil, err
}

// decodeTexture returns a compiled texture's top mip as a PNG.
func decodeTexture(compiled []byte) ([]byte, error) {
	read, err := texture.Read(compiled)
	if err != nil {
		return nil, err
	}
	img, err := read.Image()
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := encoder.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// hero answers with the picture that name, <hero id>/<heroimagestyle>, names.
func (p *Page) hero(w http.ResponseWriter, name string) {
	id, look, _ := strings.Cut(name, "/")
	picture, ok := strings.CutPrefix(p.game.heroPicture(id, look), "file://{images}/")
	if !ok {
		http.NotFound(w, nil)
		return
	}
	p.image(w, picture)
}

// text answers with the game's English text for each token its query names, by
// the lowercase token, and the name of each hero, by hero/<id>. The JSON object
// leaves out one the game has no text for.
func (p *Page) text(w http.ResponseWriter, query url.Values) {
	found := make(map[string]string, len(query["token"])+len(query["hero"]))
	for _, id := range query["hero"] {
		if name := p.game.heroName(id); name != "" {
			found["hero/"+id] = name
		}
	}
	for _, token := range query["token"] {
		token = strings.ToLower(token)
		if text, ok := p.game.text()[token]; ok {
			found[token] = text
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(found)
}

// stockSheet answers with one of the game's own style sheets, such as
// citadel_base_styles.css, and reports whether the game has it.
func (p *Page) stockSheet(w http.ResponseWriter, compiled string) bool {
	data, err := p.game.read(path.Join(check.ContentDir, "styles", compiled))
	if err != nil {
		return false
	}
	source, err := panorama.DecompileStyle(data)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return true
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	_, _ = w.Write([]byte(source))
	return true
}
