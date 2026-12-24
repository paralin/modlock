package studio

import (
	"net/http"
	"strconv"

	"github.com/paralin/modlock/source2/texture"
)

// readTexture reads the header of the texture r names and locates its mips.
func (a *Assets) readTexture(r *http.Request) (*texture.Texture, error) {
	data, err := a.readFile(r.PathValue("name"))
	if err != nil {
		return nil, err
	}
	t, err := texture.Read(data)
	return t, fail(http.StatusNotFound, err)
}

// texture answers a texture's header.
func (a *Assets) texture(w http.ResponseWriter, r *http.Request) error {
	t, err := a.readTexture(r)
	if err != nil {
		return err
	}
	_, served := t.MipSize(0)
	return writeMessage(w, &Texture{
		Width:        uint32(t.Width),
		Height:       uint32(t.Height),
		Depth:        uint32(t.Depth),
		Format:       uint32(t.Format),
		Mips:         uint32(t.Mips),
		Cube:         t.Flags&texture.FlagCube != 0,
		Volume:       t.Flags&texture.FlagVolume != 0,
		Served:       served,
		AverageColor: t.Reflectivity(),
	})
}

// mips answers the stored bytes of every mip from the given one down to the
// smallest, smallest first as the file stores them: one range of the file,
// read in place.
func (a *Assets) mips(w http.ResponseWriter, r *http.Request) error {
	// Read the header.
	t, err := a.readTexture(r)
	if err != nil {
		return err
	}

	// Answer the range, or why the mip cannot be served.
	from, _ := strconv.Atoi(r.PathValue("from"))
	stored, err := t.Stored(from)
	if err != nil {
		return fail(http.StatusUnprocessableEntity, err)
	}
	return writeBytes(w, "application/octet-stream", stored)
}
