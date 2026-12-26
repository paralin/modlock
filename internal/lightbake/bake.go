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
	//go:embed shaders/direct_bvh.spv
	directBVHCode []byte
	//go:embed shaders/gather.spv
	gatherCode []byte
	//go:embed shaders/gather_bvh.spv
	gatherBVHCode []byte
	//go:embed shaders/settle.spv
	settleCode []byte
	//go:embed shaders/probe.spv
	probeCode []byte
	//go:embed shaders/probe_bvh.spv
	probeBVHCode []byte
	//go:embed shaders/view.spv
	viewCode []byte
	//go:embed shaders/view_bvh.spv
	viewBVHCode []byte
)

// job is the shaders' Job.
type job struct {
	// scene through cellLights are the addresses of what the shaders read: the
	// lights reaching a grid cell are a run of cellLights.
	scene, triangles, texels, atlas, lights, glows, cells, cellLights uint64
	// direct through probes are the addresses of what they write.
	direct, indirect, scratch, radiosity, probes uint64
	// bvhNodes and bvhTriangles hold the BVH2 when tracing without hardware ray queries.
	bvhNodes, bvhTriangles uint64

	// gridOrigin, gridCell and gridSize place the grid of lights in the world.
	gridOrigin vec3
	gridCell   float32
	gridSize   [3]uint32
	lightCount uint32

	// sky and ground are the even light from above and below, and width is the
	// lightmap's.
	sky    vec3
	width  uint32
	ground vec3
	// bias is how far off its surface a ray starts.
	bias float32
}

// Baker holds a scene on the GPU and lights it.
type Baker struct {
	scene  *Scene
	device *vulkan.Device
	log    io.Writer

	// texels are the light samples, and atlas finds each lightmap texel's.
	texels []texel
	atlas  []uint32
	// job is what the shaders work from, and sent its copy on the GPU.
	job  job
	sent *vulkan.Buffer

	// direct and indirect hold each sample's light.
	direct, indirect *vulkan.Buffer
	shaders          map[string]*vulkan.Shader
}

// NewBaker sends a scene to the GPU, writing each step's time to log.
func NewBaker(device *vulkan.Device, scene *Scene, log io.Writer) (*Baker, error) {
	// Build the shaders for the device's tracing path.
	b := &Baker{scene: scene, device: device, log: log, shaders: map[string]*vulkan.Shader{}}
	sources := map[string][]byte{"direct": directCode, "gather": gatherCode, "settle": settleCode, "probe": probeCode, "view": viewCode}
	if !device.RayQuery {
		sources = map[string][]byte{"direct": directBVHCode, "gather": gatherBVHCode, "settle": settleCode, "probe": probeBVHCode, "view": viewBVHCode}
	}
	for name, code := range sources {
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

	// Build the acceleration structure or compute BVH.
	began = time.Now()
	j := &b.job
	if device.RayQuery {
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
		j.scene = traced.Address
	} else {
		nodes, tris := buildBVH(scene.triangles)
		if err := stderrors.Join(
			send(device, &j.bvhNodes, nodes),
			send(device, &j.bvhTriangles, tris),
		); err != nil {
			return nil, err
		}
	}

	// Send everything else.
	j.gridOrigin, j.gridCell, j.gridSize = lights.origin, lights.cell, lights.size
	j.lightCount, j.width, j.sky = uint32(len(scene.lights)), uint32(scene.size), scene.sky
	j.ground, j.bias = scale(scene.sky, 0.2), 0.25
	if err := stderrors.Join(
		send(device, &j.triangles, scene.triangles),
		send(device, &j.texels, b.texels),
		send(device, &j.atlas, b.atlas),
		send(device, &j.lights, append([]light{}, scene.lights...)),
		send(device, &j.glows, scene.glows),
		send(device, &j.cells, lights.first),
		send(device, &j.cellLights, lights.items),
	); err != nil {
		return nil, err
	}

	// Make room for the light itself.
	const sumSize, colorSize = 24, 4
	var err error
	var scratch, radiosity *vulkan.Buffer // the shaders alone use these
	for _, one := range []struct {
		buffer  **vulkan.Buffer
		address *uint64
		size    int
	}{
		{&b.direct, &j.direct, sumSize},
		{&b.indirect, &j.indirect, sumSize},
		{&scratch, &j.scratch, sumSize},
		{&radiosity, &j.radiosity, colorSize},
	} {
		if *one.buffer, err = room(device, one.address, len(b.texels)*one.size); err != nil {
			return nil, err
		}
	}
	mode := "ray query"
	if !device.RayQuery {
		mode = "compute BVH"
	}
	b.step("loaded", began, "%s (%s)", device.Name, mode)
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

// sendJob sends the job itself, in place of the one sent before.
func (b *Baker) sendJob() error {
	// Send the new one first, so a failure keeps the old.
	sent, err := vulkan.Send(b.device, []job{b.job})
	if err != nil {
		return err
	}

	// The GPU is idle between dispatches, so nothing reads the old one.
	b.sent.Free()
	b.sent = sent
	return nil
}

// output makes room for what the next dispatches write and tells the shaders
// where it is. The caller frees it.
func (b *Baker) output(size int) (*vulkan.Buffer, error) {
	// Make the room.
	buffer, err := room(b.device, &b.job.probes, size)
	if err != nil {
		return nil, err
	}

	// Send its address with the job.
	if err := b.sendJob(); err != nil {
		buffer.Free()
		return nil, err
	}
	return buffer, nil
}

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
	// Job is the job's address.
	Job uint64
	// First is the run's first item.
	First uint32
	// Count is how many items it has.
	Count uint32
}

// over dispatches a shader across count items in runs short enough that the
// system never thinks the GPU has hung, growing or shrinking each by the
// time the last one took.
func over[T any](b *Baker, name string, count int, constants *T, at *span) error {
	// Aim each dispatch at a tenth of a second.
	const target, group = 100 * time.Millisecond, 64
	at.Job = b.sent.Address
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
