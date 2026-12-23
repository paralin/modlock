package lightbake

import (
	_ "embed"
	stderrors "errors"
	"fmt"
	"io"
	"time"

	"github.com/paralin/modlock/internal/vulkan"
	"github.com/pkg/errors"
)

// The shaders, built from the sources beside them by scripts/gen-shaders.sh.
var (
	//go:embed shaders/direct.spv
	directCode []byte
	//go:embed shaders/gather.spv
	gatherCode []byte
	//go:embed shaders/settle.spv
	settleCode []byte
	//go:embed shaders/probe.spv
	probeCode []byte
	//go:embed shaders/view.spv
	viewCode []byte
)

// Quality is how much work a bake does.
type Quality struct {
	// Shadow is the rays each quarter of a texel sends to each light.
	Shadow int
	// Bounces is how many times light bounces before the last gathering.
	Bounces int
	// Bounce is the rays a texel gathers with for each of those.
	Bounce int
	// Gather is the rays of the last gathering, whose light is kept.
	Gather int
	// Smooth is how far the last gathering is averaged, in texels.
	Smooth int
	// Probe is the rays each light probe gathers with.
	Probe int
	// Reflect is the rays each texel of a reflection averages.
	Reflect int
}

// The bakes offered: a look at a change, and one to publish.
var (
	Draft = Quality{Shadow: 3, Bounces: 3, Bounce: 12, Gather: 96, Smooth: 3, Probe: 128, Reflect: 1}
	Final = Quality{Shadow: 6, Bounces: 5, Bounce: 32, Gather: 256, Smooth: 2, Probe: 1024, Reflect: 8}
)

// job is the shaders' Job.
type job struct {
	Scene, Triangles, Texels, Atlas, Lights, Glows, Cells, CellLights uint64
	Direct, Indirect, Scratch, Radiosity, Probes                      uint64

	GridOrigin vec3
	GridCell   float32
	GridSize   [3]uint32
	LightCount uint32
	Sky        vec3
	Width      uint32
	Ground     vec3
	Bias       float32
}

// Baker holds a scene on the GPU and lights it.
type Baker struct {
	scene  *Scene
	device *vulkan.Device
	log    io.Writer

	texels  []texel
	atlas   []uint32
	job     job
	address uint64

	direct, indirect *vulkan.Buffer
	shaders          map[string]*vulkan.Shader
}

// NewBaker sends a scene to the GPU, writing each step's time to log.
func NewBaker(device *vulkan.Device, scene *Scene, log io.Writer) (*Baker, error) {
	b := &Baker{scene: scene, device: device, log: log, shaders: map[string]*vulkan.Shader{}}
	for name, code := range map[string][]byte{"direct": directCode, "gather": gatherCode, "settle": settleCode, "probe": probeCode, "view": viewCode} {
		shader, err := device.Shader(code)
		if err != nil {
			return nil, errors.Wrap(err, name)
		}
		b.shaders[name] = shader
	}

	// Place the light samples and sort the lights.
	began := time.Now()
	b.texels, b.atlas = scene.texels()
	lights := scene.lightGrid()
	b.step("charted", began, "%d samples, %d triangles, %d lights", len(b.texels), len(scene.triangles), len(scene.lights))

	// Build the acceleration structure.
	began = time.Now()
	positions := make([][3]vec3, len(scene.triangles))
	for i := range positions {
		positions[i] = scene.triangles[i].Position
	}
	soup, err := vulkan.Send(device, positions)
	if err != nil {
		return nil, err
	}
	traced, err := device.Scene(soup, len(positions))
	if err != nil {
		return nil, err
	}
	soup.Free()

	// Send everything else.
	j := &b.job
	j.Scene = traced.Address
	j.GridOrigin, j.GridCell, j.GridSize = lights.origin, lights.cell, lights.size
	j.LightCount, j.Width, j.Sky = uint32(len(scene.lights)), uint32(scene.size), scene.sky
	j.Ground, j.Bias = scale(scene.sky, 0.2), 0.25
	if err := stderrors.Join(
		send(device, &j.Triangles, scene.triangles),
		send(device, &j.Texels, b.texels),
		send(device, &j.Atlas, b.atlas),
		send(device, &j.Lights, append([]light{}, scene.lights...)),
		send(device, &j.Glows, scene.glows),
		send(device, &j.Cells, lights.first),
		send(device, &j.CellLights, lights.items),
	); err != nil {
		return nil, err
	}

	// Make room for the light itself.
	const sumSize = 24
	if b.direct, err = room(device, &j.Direct, len(b.texels)*sumSize); err != nil {
		return nil, err
	}
	if b.indirect, err = room(device, &j.Indirect, len(b.texels)*sumSize); err != nil {
		return nil, err
	}
	if _, err = room(device, &j.Scratch, len(b.texels)*sumSize); err != nil {
		return nil, err
	}
	if _, err = room(device, &j.Radiosity, len(b.texels)*4); err != nil {
		return nil, err
	}
	b.step("loaded", began, "%s", device.Name)
	return b, b.sendJob()
}

// send puts data on the device and notes its address.
func send[T any](device *vulkan.Device, address *uint64, data []T) error {
	buffer, err := vulkan.Send(device, data)
	if err == nil {
		*address = buffer.Address
	}
	return err
}

// room allocates size bytes on the device and notes their address.
func room(device *vulkan.Device, address *uint64, size int) (*vulkan.Buffer, error) {
	buffer, err := device.Buffer(size, vulkan.OnDevice)
	if err == nil {
		*address = buffer.Address
	}
	return buffer, err
}

// sendJob sends the job itself.
func (b *Baker) sendJob() error { return send(b.device, &b.address, []job{b.job}) }

// step logs a finished step and how long it took.
func (b *Baker) step(name string, began time.Time, format string, args ...any) {
	fmt.Fprintf(b.log, "%-10s %6.2fs  %s\n", name, time.Since(began).Seconds(), fmt.Sprintf(format, args...))
}

// note logs what the map's author may want to change.
func (b *Baker) note(format string, args ...any) {
	fmt.Fprintf(b.log, "%-10s %s\n", "note", fmt.Sprintf(format, args...))
}

// span is the run of items one dispatch works on, which every shader's push
// constants start with.
type span struct {
	Job          uint64
	First, Count uint32
}

// over dispatches a shader across count items in runs short enough that the
// system never thinks the GPU has hung, growing or shrinking each by the
// time the last one took.
func over[T any](b *Baker, name string, count int, constants *T, at *span) error {
	// Aim each dispatch at a tenth of a second.
	const target = 100 * time.Millisecond
	const group = 64
	at.Job = b.address
	run := 1 << 14
	for first := 0; first < count; {
		// Run one dispatch.
		n := min(run, count-first, 65535*group)
		at.First, at.Count = uint32(first), uint32(n)
		began := time.Now()
		if err := vulkan.Run(b.shaders[name], constants, (n+group-1)/group); err != nil {
			return errors.Wrap(err, name)
		}

		// Size the next by it.
		first += n
		took := max(time.Since(began), time.Millisecond)
		run = max(min(int(float64(n)*float64(target)/float64(took)), run*8), group)
	}
	return nil
}

// Light fills the lightmap: light straight from every light, then light that
// has bounced, gathered again and again as each pass adds a bounce.
func (b *Baker) Light(q Quality) error {
	// Light everything directly.
	began := time.Now()
	direct := struct {
		span
		Samples, Seed uint32
	}{Samples: uint32(q.Shadow), Seed: 1}
	if err := over(b, "direct", len(b.texels), &direct, &direct.span); err != nil {
		return err
	}
	b.step("direct", began, "%d shadow rays a light", q.Shadow*4)

	// Bounce it.
	began = time.Now()
	for pass := range q.Bounces {
		if err := b.bounce(q.Bounce, 2, uint32(pass+2)); err != nil {
			return err
		}
	}
	b.step("bounce", began, "%d bounces of %d rays", q.Bounces, q.Bounce)

	// Gather once more, with enough rays to keep.
	began = time.Now()
	if err := b.bounce(q.Gather, q.Smooth, 101); err != nil {
		return err
	}
	b.step("gather", began, "%d rays", q.Gather)
	return nil
}

// bounce gathers what the last pass sent out, averages it over smooth texels
// and sends it out again.
func (b *Baker) bounce(rays, smooth int, seed uint32) error {
	gather := struct {
		span
		Samples, Seed uint32
		Brightest     float32
	}{Samples: uint32(rays), Seed: seed * 0x9e3779b9, Brightest: 64}
	if err := over(b, "gather", len(b.texels), &gather, &gather.span); err != nil {
		return err
	}
	settle := struct {
		span
		Radius, Reversed uint32
	}{Radius: uint32(smooth)}
	return over(b, "settle", len(b.texels), &settle, &settle.span)
}

// Volume is a box of light probes.
type Volume struct {
	// Cells is how many probes stand along each axis.
	Cells [3]int
	// Low and High are the box's corners in its own space, and Place moves
	// it into the world.
	Low, High vec3
	Place     []float32
}

// probeFloats is what the shader writes for each probe: six colors and the
// share of its rays that met a surface's back.
const probeFloats = 19

// buried is the share of such rays that marks a probe as inside a solid.
const buried = 0.4

// Probes lights a volume's probes, after Light.
func (b *Baker) Probes(v Volume, q Quality) ([]float32, error) {
	// Find the first probe and the steps between them.
	probes := struct {
		span
		Samples, Seed uint32
		Corner        vec3
		Across        uint32
		StepX         vec3
		Deep          uint32
		StepY         vec3
		Brightest     float32
		StepZ         vec3
	}{Samples: uint32(q.Probe), Seed: 77, Across: uint32(v.Cells[0]), Deep: uint32(v.Cells[1]), Brightest: 64}
	corner := v.Low
	for a, step := range []*vec3{&probes.StepX, &probes.StepY, &probes.StepZ} {
		var along vec3
		along[a] = (v.High[a] - v.Low[a]) / float32(v.Cells[a])
		corner[a] += along[a] / 2
		*step = move(v.Place, along, 0)
	}
	probes.Corner = move(v.Place, corner, 1)

	// Light them.
	count := v.Cells[0] * v.Cells[1] * v.Cells[2]
	buffer, err := room(b.device, &b.job.Probes, count*probeFloats*4)
	if err != nil {
		return nil, err
	}
	defer buffer.Free()
	if err := b.sendJob(); err != nil {
		return nil, err
	}
	if err := over(b, "probe", count, &probes, &probes.span); err != nil {
		return nil, err
	}
	return vulkan.Receive[float32](b.device, buffer)
}
