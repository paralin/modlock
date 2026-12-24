package vconsole

import (
	"bytes"
	"context"
	"encoding/binary"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pkg/errors"
)

// DefaultSettleFrames is how many frames a screenshot lets pass after the
// commands before it.
const DefaultSettleFrames = 3

// screenshotWait is how long the game may take to send a picture.
const screenshotWait = 30 * time.Second

// Screenshot is a picture of the game with its interface.
type Screenshot struct {
	// JPEG is the picture as the game sent it.
	JPEG []byte
	// Width is its width in pixels.
	Width int
	// Height is its height in pixels.
	Height int
}

// Screenshot lets frames pass, so earlier commands show, and returns the frame
// the game then draws.
func (s *Session) Screenshot(ctx context.Context, frames int) (*Screenshot, error) {
	// Let the frames pass.
	end, err := s.take(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	for range frames {
		if err := s.client.Frame(ctx); err != nil {
			return nil, err
		}
	}

	// Take the picture.
	limited, cancel := context.WithTimeout(ctx, screenshotWait)
	defer cancel()
	data, err := s.client.RequestScreenshot(limited)
	if err != nil {
		if ctx.Err() == nil && limited.Err() != nil {
			return nil, errors.Errorf("the game sent no picture within %s; it draws only while its window shows", screenshotWait)
		}
		return nil, err
	}

	// Read its size.
	config, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, errors.Wrap(err, "read the game's picture")
	}
	return &Screenshot{JPEG: data, Width: config.Width, Height: config.Height}, nil
}

// PNG returns the picture encoded as a PNG.
func (s *Screenshot) PNG() ([]byte, error) {
	// Read the game's own picture.
	picture, err := jpeg.Decode(bytes.NewReader(s.JPEG))
	if err != nil {
		return nil, errors.Wrap(err, "decode the game's picture")
	}

	// Write it again as a PNG.
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, picture); err != nil {
		return nil, errors.Wrap(err, "encode the picture")
	}
	return encoded.Bytes(), nil
}

// Save writes the picture to path, creating its directory: as the game's own
// bytes for a .jpg or .jpeg, and as a PNG for a .png.
func (s *Screenshot) Save(path string) error {
	// Encode the picture as path names it.
	data := s.JPEG
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg":
	case ".png":
		var err error
		if data, err = s.PNG(); err != nil {
			return err
		}
	default:
		return errors.Errorf("%s names no picture; end it in .png or .jpg", path)
	}

	// Write it.
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// screenshotData is where a TagScreenshot payload's JPEG starts, after the
// request's ID and four bytes of garbage.
const screenshotData = 12

// RequestScreenshot returns the last frame the game drew, with its interface,
// as the JPEG the game sent. A covered or minimized window draws no frames, so
// its picture is old.
func (c *Client) RequestScreenshot(ctx context.Context) ([]byte, error) {
	// Expect the picture under an ID. The game's own requests use zero.
	id := rand.Uint64() | 1
	picture := make(chan []byte, 1)
	c.mu.Lock()
	c.pictures[id] = picture
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.pictures, id)
	}()

	// Ask, and wait.
	payload := binary.LittleEndian.AppendUint64(nil, id)
	if err := c.send(Packet{Tag: TagScreenshot, Version: ScreenshotVersion, Payload: payload}); err != nil {
		return nil, err
	}
	select {
	case jpeg := <-picture:
		return jpeg, nil
	case <-c.done:
		return nil, c.Err()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// jpegStart is the first bytes of every JPEG.
var jpegStart = []byte{0xff, 0xd8, 0xff}

// handleScreenshot passes a picture to the request it answers. One nobody
// waits for any more is dropped.
func (c *Client) handleScreenshot(payload []byte) error {
	// Refuse a picture the caller could not read.
	if len(payload) < screenshotData || !bytes.HasPrefix(payload[screenshotData:], jpegStart) {
		return errors.New("the screenshot holds no JPEG")
	}

	// Find the request by its ID.
	id := binary.LittleEndian.Uint64(payload)
	c.mu.Lock()
	defer c.mu.Unlock()
	if picture, ok := c.pictures[id]; ok {
		delete(c.pictures, id)
		picture <- payload[screenshotData:]
	}
	return nil
}
