package lightbake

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

// The bakes offered.
var (
	// Draft is a look at a change.
	Draft = Quality{Shadow: 3, Bounces: 3, Bounce: 12, Gather: 96, Smooth: 3, Probe: 128, Reflect: 1}
	// Final is a bake to publish.
	Final = Quality{Shadow: 6, Bounces: 5, Bounce: 32, Gather: 256, Smooth: 2, Probe: 1024, Reflect: 8}
)
