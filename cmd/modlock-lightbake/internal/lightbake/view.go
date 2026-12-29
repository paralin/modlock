package lightbake

import (
	"bufio"
	"image"
	"image/png"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/paralin/modlock/cmd/modlock-lightbake/internal/lightbake/vulkan"
	"github.com/pkg/errors"
)

// Pose is a named camera: where it stands and its pitch and yaw in degrees,
// as the game's setpos and setang take them.
type Pose struct {
	// Name is the camera's name.
	Name string
	// Eye is where it stands.
	Eye vec3
	// Pitch is how far it looks down.
	Pitch float64
	// Yaw is how far it is turned.
	Yaw float64
}

// ReadPoses reads cameras from a file, one NAME X Y Z PITCH YAW a line.
func ReadPoses(path string) ([]Pose, error) {
	// Open the file.
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	// Read each line, without its comment.
	var out []Pose
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		text, _, _ := strings.Cut(lines.Text(), "#")
		fields := strings.Fields(text)
		if len(fields) == 0 {
			continue
		}
		var n [5]float64
		if len(fields) < 6 {
			return nil, errors.Errorf("%q is not NAME X Y Z PITCH YAW", text)
		}
		for i := range n {
			if n[i], err = strconv.ParseFloat(fields[i+1], 64); err != nil {
				return nil, err
			}
		}
		out = append(out, Pose{fields[0], vec3{float32(n[0]), float32(n[1]), float32(n[2])}, n[3], n[4]})
	}
	return out, lines.Err()
}

// camera is the view shader's constants: a picture of what is seen from Eye.
type camera struct {
	span
	// Samples is the rays each pixel averages.
	Samples uint32
	// Width is the picture's width in pixels.
	Width uint32
	// Eye is where the camera stands.
	Eye vec3
	// Height is the picture's height in pixels.
	Height uint32
	// Forward is the direction it looks.
	Forward vec3
	// Slope is the tangent of half the vertical field of view.
	Slope float32
	// Right is the direction to its right.
	Right vec3
	// Up is the direction above it.
	Up vec3
}

// View draws the lit scene from a camera, after Light, each surface in its
// one color.
func (b *Baker) View(pose Pose, width, height int, fov, exposure float64) (image.Image, error) {
	// Aim the camera.
	pitch, yaw := pose.Pitch*math.Pi/180, pose.Yaw*math.Pi/180
	forward := vec3{float32(math.Cos(pitch) * math.Cos(yaw)), float32(math.Cos(pitch) * math.Sin(yaw)), float32(-math.Sin(pitch))}
	right := vec3{float32(math.Sin(yaw)), float32(-math.Cos(yaw)), 0}
	view := camera{
		Samples: 8, Width: uint32(width), Height: uint32(height), Eye: pose.Eye, Forward: forward,
		Slope: float32(math.Tan(fov * math.Pi / 360)), Right: right, Up: cross(right, forward),
	}

	// Draw into the probes' place in the job.
	buffer, err := room(b.device, &b.job.Probes, width*height*12)
	if err != nil {
		return nil, err
	}
	defer buffer.Free()
	if err := b.sendJob(); err != nil {
		return nil, err
	}
	if err := over(b, "view", width*height, &view, &view.span); err != nil {
		return nil, err
	}
	pixels, err := vulkan.Receive[vec3](b.device, buffer)
	if err != nil {
		return nil, err
	}

	// Map its range to the screen's with a filmic curve.
	out := image.NewNRGBA(image.Rect(0, 0, width, height))
	for i, c := range pixels {
		for k := range c {
			x := max(float64(c[k])*exposure*0.6, 0)
			y := x * (2.51*x + 0.03) / (x*(2.43*x+0.59) + 0.14)
			out.Pix[i*4+k] = uint8(math.Pow(min(y, 1), 1/2.2)*255 + 0.5)
		}
		out.Pix[i*4+3] = 255
	}
	return out, nil
}

// SavePNG writes a picture.
func SavePNG(path string, picture image.Image) error {
	// Report a failed close, which can lose what was written.
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := png.Encode(file, picture); err != nil {
		return err
	}
	return file.Close()
}
