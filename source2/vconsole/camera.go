package vconsole

import (
	"bytes"
	"context"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/errors"
)

// Vector is a position in units, or a pitch, yaw and roll in degrees with a
// positive pitch looking down.
type Vector [3]float64

// String formats the vector as console arguments.
func (v Vector) String() string {
	return number(v[0]) + " " + number(v[1]) + " " + number(v[2])
}

// near reports whether two vectors differ by at most tolerance on each axis.
func (v Vector) near(other Vector, tolerance float64) bool {
	for i := range v {
		if math.Abs(v[i]-other[i]) > tolerance {
			return false
		}
	}
	return true
}

// Camera is where the game draws from.
type Camera struct {
	// Position is the camera's position.
	Position Vector
	// Angles are the camera's angles.
	Angles Vector
}

// eyeHeight is how far the eye stands above the position setpos sets.
const eyeHeight = 64

// hideout is the map that greets a player with an intro view.
const hideout = "dl_hideout"

// introModifier holds the hideout's title view over the player's hero.
const introModifier = "modifier_citadel_hideout_intro"

const (
	// cameraLimit is how long a moved camera may take to stop.
	cameraLimit = 2 * time.Second
	// cameraStill is how long the camera must hold still to have stopped,
	// which spans several server ticks.
	cameraStill = 150 * time.Millisecond
	// cameraPause spaces out the readings, since each writes to the log.
	cameraPause = 16 * time.Millisecond
	// introWait is how long after a map load the intro may take to start.
	introWait = 5 * time.Second
)

// ReadCamera returns the camera. Deadlock draws from behind the hero, and
// that third-person camera is what it reports, not the hero's eye.
func (s *Session) ReadCamera(ctx context.Context) (Camera, error) {
	end, err := s.take(ctx)
	if err != nil {
		return Camera{}, err
	}
	defer end()
	return s.camera(ctx)
}

// camera reads the camera. Callers hold a turn.
func (s *Session) camera(ctx context.Context) (Camera, error) {
	lines, err := s.run(ctx, "getpos")
	if err != nil {
		return Camera{}, err
	}
	for _, line := range lines {
		if camera, ok := parseCamera(line.Text); ok {
			return camera, nil
		}
	}
	return Camera{}, errors.New("the game reports no camera; it needs a loaded map and sv_cheats 1")
}

// parseCamera reads what getpos prints: setpos X Y Z;setang PITCH YAW ROLL.
func parseCamera(text string) (Camera, bool) {
	fields := strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r == ';' })
	if len(fields) < 8 || fields[0] != "setpos" || fields[4] != "setang" {
		return Camera{}, false
	}
	var camera Camera
	for i := range 3 {
		position, err := strconv.ParseFloat(fields[1+i], 64)
		if err != nil {
			return Camera{}, false
		}
		angle, err := strconv.ParseFloat(fields[5+i], 64)
		if err != nil {
			return Camera{}, false
		}
		camera.Position[i], camera.Angles[i] = position, angle
	}
	return camera, true
}

// SetCamera moves the player's eye to position and turns it to angles, leaving
// out either when nil, then waits for the camera to stop and returns it. The
// game needs sv_cheats 1, and noclip to hold the player in the air. The third
// person camera follows behind the eye, so its position differs from the one
// asked for. In the hideout it first removes the intro, which draws the game
// from elsewhere.
func (s *Session) SetCamera(ctx context.Context, position, angles *Vector) (Camera, error) {
	// Check the move before the game sees it.
	for _, v := range []*Vector{position, angles} {
		if v == nil {
			continue
		}
		for _, axis := range v {
			if math.IsNaN(axis) || math.IsInf(axis, 0) {
				return Camera{}, errors.New("a camera's position and angles must be finite")
			}
		}
	}
	end, err := s.take(ctx)
	if err != nil {
		return Camera{}, err
	}
	defer end()
	if s.client.Map() == hideout {
		if _, err := s.removeIntro(ctx, 0); err != nil {
			return Camera{}, err
		}
	}

	// Move the player, whose position is at the feet.
	var commands []string
	if position != nil {
		feet := *position
		feet[2] -= eyeHeight
		commands = append(commands, "setpos "+feet.String())
	}
	if angles != nil {
		commands = append(commands, "setang "+angles.String())
	}
	if _, err := s.run(ctx, strings.Join(commands, "; ")); err != nil {
		return Camera{}, err
	}
	return s.settle(ctx)
}

// settle reads the camera until it holds still, and returns the last reading.
// Callers hold a turn.
func (s *Session) settle(ctx context.Context) (Camera, error) {
	camera, err := s.camera(ctx)
	if err != nil {
		return Camera{}, err
	}
	start := time.Now()
	still := start
	for time.Since(start) < cameraLimit && time.Since(still) < cameraStill {
		if err := pause(ctx, cameraPause); err != nil {
			return Camera{}, err
		}
		next, err := s.camera(ctx)
		if err != nil {
			return Camera{}, err
		}
		if !next.Position.near(camera.Position, 0.01) || !next.Angles.near(camera.Angles, 0.01) {
			still = time.Now()
		}
		camera = next
	}
	return camera, nil
}

// RemoveHideoutIntro ends the title view the hideout opens with, so that the
// camera follows the hero, and reports whether it was there. The game gives the
// hero the intro a moment after the map loads, so the call waits for it.
func (s *Session) RemoveHideoutIntro(ctx context.Context) (bool, error) {
	end, err := s.take(ctx)
	if err != nil {
		return false, err
	}
	defer end()
	return s.removeIntro(ctx, introWait)
}

// removeIntro ends the hideout's intro, waiting at most wait for it to start.
// Callers hold a turn.
func (s *Session) removeIntro(ctx context.Context, wait time.Duration) (bool, error) {
	// Look for the intro, whose start the game does not log.
	s.mu.Lock()
	gone := s.introGone
	s.mu.Unlock()
	if gone {
		return false, nil
	}
	start := time.Now()
	for {
		lines, err := s.run(ctx, "modifier_dump player")
		if err != nil {
			return false, err
		}
		if containsText(lines, introModifier) {
			break
		}
		if time.Since(start) >= wait {
			return false, nil
		}
		if err := pause(ctx, 100*time.Millisecond); err != nil {
			return false, err
		}
	}

	// Remove it, and wait while the camera moves to the hero.
	if _, err := s.run(ctx, "modifier_remove "+introModifier+" player"); err != nil {
		return false, err
	}
	s.mu.Lock()
	s.introGone = true
	s.mu.Unlock()
	_, err := s.settle(ctx)
	return true, err
}

// containsText reports whether a line holds text.
func containsText(lines []Line, text string) bool {
	for i := range lines {
		if strings.Contains(lines[i].Text, text) {
			return true
		}
	}
	return false
}

// pause waits for d or the end of ctx.
func pause(ctx context.Context, d time.Duration) error {
	//gostyle:timer deadline
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// DefaultSettleFrames is how many frames a screenshot lets pass after the
// commands before it.
const DefaultSettleFrames = 3

// screenshotWait is how long the game may take to send a picture.
const screenshotWait = 30 * time.Second

// Screenshot is a picture of the game with its interface.
type Screenshot struct {
	// JPEG is the picture as the game sent it.
	JPEG []byte
	// Width and Height are its size in pixels.
	Width, Height int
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
	config, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, errors.Wrap(err, "read the game's picture")
	}
	return &Screenshot{JPEG: data, Width: config.Width, Height: config.Height}, nil
}

// PNG returns the picture encoded as a PNG.
func (s *Screenshot) PNG() ([]byte, error) {
	picture, err := jpeg.Decode(bytes.NewReader(s.JPEG))
	if err != nil {
		return nil, errors.Wrap(err, "decode the game's picture")
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, picture); err != nil {
		return nil, errors.Wrap(err, "encode the picture")
	}
	return encoded.Bytes(), nil
}

// Save writes the picture to path, creating its directory: as the game's own
// bytes for a .jpg or .jpeg, and as a PNG for a .png.
func (s *Screenshot) Save(path string) error {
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
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
