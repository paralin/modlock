package lightbake

import (
	_ "embed"
	stderrors "errors"
	"fmt"
	"io"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/paralin/modlock/internal/lightbake/vulkan"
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

	// Send it all.
	began = time.Now()
	if err := b.sendSurfaces(); err != nil {
		return nil, err
	}
	if err := b.sendScene(lights); err != nil {
		return nil, err
	}
	if err := b.makeRoom(); err != nil {
		return nil, err
	}
	b.step("loaded", began, "%s", device.Name)
	return b, b.sendJob()
}

// sendSurfaces builds the structure rays are traced against.
func (b *Baker) sendSurfaces() error {
	positions := b.scene.positions()
	soup, err := vulkan.Send(b.device, positions)
	if err != nil {
		return err
	}
	traced, err := b.device.Scene(soup, len(positions))
	if err != nil {
		return err
	}
	soup.Free()
	b.job.Scene = traced.Address
	return nil
}

// sendScene sends the rest of the scene, its lights sorted into cells.
func (b *Baker) sendScene(lights *grid) error {
	j, scene := &b.job, b.scene
	j.GridOrigin, j.GridCell, j.GridSize = lights.origin, lights.cell, lights.size
	j.LightCount, j.Width, j.Sky = uint32(len(scene.lights)), uint32(scene.size), scene.sky
	j.Ground, j.Bias = scale(scene.sky, 0.2), 0.25
	return stderrors.Join(
		send(b.device, &j.Triangles, scene.triangles),
		send(b.device, &j.Texels, b.texels),
		send(b.device, &j.Atlas, b.atlas),
		send(b.device, &j.Lights, append([]light{}, scene.lights...)),
		send(b.device, &j.Glows, scene.glows),
		send(b.device, &j.Cells, lights.first),
		send(b.device, &j.CellLights, lights.items),
	)
}

// makeRoom allocates the light itself: a sum of directions and colors for each
// sample, and the light it sends back.
func (b *Baker) makeRoom() (err error) {
	const sumSize = 24
	if b.direct, err = room(b.device, &b.job.Direct, len(b.texels)*sumSize); err != nil {
		return err
	}
	if b.indirect, err = room(b.device, &b.job.Indirect, len(b.texels)*sumSize); err != nil {
		return err
	}
	if _, err = room(b.device, &b.job.Scratch, len(b.texels)*sumSize); err != nil {
		return err
	}
	_, err = room(b.device, &b.job.Radiosity, len(b.texels)*4)
	return err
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

// parallel calls work for every index below n across the CPU's threads, in
// runs of step.
func parallel(n, step int, work func(from, to int)) {
	var next atomic.Int64
	var group sync.WaitGroup
	for range runtime.NumCPU() {
		group.Go(func() {
			for {
				from := int(next.Add(int64(step))) - step
				if from >= n {
					return
				}
				work(from, min(from+step, n))
			}
		})
	}
	group.Wait()
}
