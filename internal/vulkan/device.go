package vulkan

import (
	"strings"
	"unsafe"

	"github.com/pkg/errors"
)

// Device is one GPU, its compute queue and the command buffer jobs run in. It
// is not safe for concurrent use.
type Device struct {
	commands

	// Name is the GPU's name as its driver reports it.
	Name string

	// physical and device are the GPU and what the program opened on it.
	physical, device uintptr
	// queue runs the jobs, and family is its kind.
	queue  uintptr
	family uint32
	// command is the command buffer every job records into.
	command uintptr
	// layout is the pipeline layout every shader shares.
	layout uint64
	// memory holds the property flags of each memory type.
	memory []uint32
}

// features2 is VkPhysicalDeviceFeatures2.
type features2 struct {
	kind     uint32
	next     unsafe.Pointer
	features [55]uint32
}

// featureInt64 is shaderInt64's position in VkPhysicalDeviceFeatures.
const featureInt64 = 40

// features12 is VkPhysicalDeviceVulkan12Features.
type features12 struct {
	kind     uint32
	next     unsafe.Pointer
	features [47]uint32
}

// The positions of the Vulkan 1.2 features the shaders use.
const (
	featureScalarLayout  = 31
	featureBufferAddress = 38
)

// structureFeatures is VkPhysicalDeviceAccelerationStructureFeaturesKHR.
type structureFeatures struct {
	kind     uint32
	next     unsafe.Pointer
	features [5]uint32
}

// rayQueryFeatures is VkPhysicalDeviceRayQueryFeaturesKHR.
type rayQueryFeatures struct {
	kind     uint32
	next     unsafe.Pointer
	rayQuery uint32
}

// Open finds the fastest GPU that can trace rays, preferring a discrete one,
// whose name contains match when it is not empty. A software device is chosen
// only when it is named or nothing else can trace rays.
func Open(match string) (*Device, error) {
	// Load the entry point that needs no instance.
	const source = "the Vulkan loader"
	proc, err := loader()
	if err != nil {
		return nil, err
	}
	d := &Device{commands: commands{}}
	if err := d.resolve(source, proc, 0, "vkCreateInstance"); err != nil {
		return nil, err
	}

	// Create an instance.
	type applicationInfo struct {
		kind                   uint32
		next                   unsafe.Pointer
		application            *byte
		version                uint32
		engine                 *byte
		engineVersion, apiVers uint32
	}
	type instanceCreateInfo struct {
		kind           uint32
		next           unsafe.Pointer
		flags          uint32
		application    *applicationInfo
		layerCount     uint32
		layers         unsafe.Pointer
		extensionCount uint32
		extensions     unsafe.Pointer
	}
	info := &instanceCreateInfo{kind: typeInstanceCreateInfo, application: &applicationInfo{kind: typeApplicationInfo, apiVers: apiVersion12}}
	instance := new(uintptr)
	if err := d.check("vkCreateInstance", info, 0, instance); err != nil {
		return nil, err
	}

	// Resolve the instance's entry points.
	if err := d.resolve(source, proc, *instance,
		"vkEnumeratePhysicalDevices", "vkGetPhysicalDeviceProperties", "vkGetPhysicalDeviceMemoryProperties",
		"vkGetPhysicalDeviceQueueFamilyProperties", "vkEnumerateDeviceExtensionProperties", "vkCreateDevice", "vkGetDeviceProcAddr",
	); err != nil {
		return nil, err
	}

	// Pick the best device, then open it.
	if err := d.pick(*instance, match); err != nil {
		return nil, err
	}
	if err := d.open(); err != nil {
		return nil, errors.Wrap(err, d.Name)
	}
	return d, nil
}

// pick chooses the physical device that can trace rays and ranks highest of
// those whose name contains match, ignoring case.
func (d *Device) pick(instance uintptr, match string) error {
	// List the devices.
	count := new(uint32)
	if err := d.check("vkEnumeratePhysicalDevices", instance, count, 0); err != nil {
		return err
	}
	if *count == 0 {
		return errors.New("no Vulkan device found")
	}
	devices := make([]uintptr, *count)
	if err := d.check("vkEnumeratePhysicalDevices", instance, count, &devices[0]); err != nil {
		return err
	}

	// Rank each that has the ray tracing extensions.
	best := 0
	for _, device := range devices[:*count] {
		// Read its name and type.
		properties := make([]uint64, devicePropertiesSize/8)
		d.call("vkGetPhysicalDeviceProperties", device, &properties[0])
		raw := unsafe.Slice((*byte)(unsafe.Pointer(&properties[0])), devicePropertiesSize)
		kind := *(*uint32)(unsafe.Pointer(&raw[16]))
		name := text(raw[deviceNameOffset : deviceNameOffset+256])
		if !d.traces(device) || !strings.Contains(strings.ToLower(name), strings.ToLower(match)) {
			continue
		}

		// Prefer a discrete GPU, then any GPU, then software.
		rank := 2
		switch kind {
		case deviceTypeDiscrete:
			rank = 3
		case deviceTypeCPU:
			rank = 1
		}
		if rank > best {
			best, d.physical, d.Name = rank, device, name
		}
	}
	if best == 0 {
		return errors.New("no Vulkan device here can trace rays")
	}
	return nil
}

// traces reports whether a physical device has the ray query extensions.
func (d *Device) traces(device uintptr) bool {
	// List its extensions.
	count := new(uint32)
	d.call("vkEnumerateDeviceExtensionProperties", device, 0, count, 0)
	if *count == 0 {
		return false
	}
	raw := make([]byte, int(*count)*extensionPropertiesSize)
	d.call("vkEnumerateDeviceExtensionProperties", device, 0, count, &raw[0])

	// Look for both.
	found := 0
	for i := range int(*count) {
		switch text(raw[i*extensionPropertiesSize:][:256]) {
		case extensionAccelStructure, extensionRayQuery:
			found++
		}
	}
	return found == 2
}

// open creates the logical device, its queue, its command buffer and the
// pipeline layout every shader shares.
func (d *Device) open() error {
	// Find a queue family that computes.
	count := new(uint32)
	d.call("vkGetPhysicalDeviceQueueFamilyProperties", d.physical, count, 0)
	families := make([]uint32, int(*count)*queueFamilyPropertiesSize/4)
	d.call("vkGetPhysicalDeviceQueueFamilyProperties", d.physical, count, &families[0])
	found := false
	for i := range *count {
		if families[int(i)*queueFamilyPropertiesSize/4]&2 != 0 {
			d.family, found = i, true
			break
		}
	}
	if !found {
		return errors.New("no compute queue")
	}

	// Ask for the features the shaders use.
	ray := &rayQueryFeatures{kind: typeRayQueryFeatures, rayQuery: bool32}
	structures := &structureFeatures{kind: typeStructureFeatures, next: unsafe.Pointer(ray)}
	structures.features[0] = bool32
	twelve := &features12{kind: typeFeatures12, next: unsafe.Pointer(structures)}
	twelve.features[featureScalarLayout] = bool32
	twelve.features[featureBufferAddress] = bool32
	core := &features2{kind: typeFeatures2, next: unsafe.Pointer(twelve)}
	core.features[featureInt64] = bool32

	// Describe its one queue.
	type queueCreateInfo struct {
		kind       uint32
		next       unsafe.Pointer
		flags      uint32
		family     uint32
		count      uint32
		priorities *float32
	}
	priority := new(float32)
	*priority = 1
	queue := &queueCreateInfo{kind: typeDeviceQueueCreateInfo, family: d.family, count: 1, priorities: priority}

	// Create the device.
	type deviceCreateInfo struct {
		kind           uint32
		next           unsafe.Pointer
		flags          uint32
		queueCount     uint32
		queues         *queueCreateInfo
		layerCount     uint32
		layers         unsafe.Pointer
		extensionCount uint32
		extensions     **byte
		features       unsafe.Pointer
	}
	extensions := []*byte{cstring(extensionAccelStructure), cstring(extensionRayQuery), cstring(extensionDeferredOperations)}
	info := &deviceCreateInfo{
		kind: typeDeviceCreateInfo, next: unsafe.Pointer(core), queueCount: 1, queues: queue,
		extensionCount: uint32(len(extensions)), extensions: &extensions[0],
	}
	device := new(uintptr)
	if err := d.check("vkCreateDevice", d.physical, info, 0, device); err != nil {
		return err
	}
	d.device = *device

	// Resolve the device's entry points and find its queue.
	if err := d.resolve("the driver", d.commands["vkGetDeviceProcAddr"], d.device,
		"vkGetDeviceQueue", "vkCreateBuffer", "vkDestroyBuffer", "vkGetBufferMemoryRequirements", "vkAllocateMemory", "vkFreeMemory",
		"vkBindBufferMemory", "vkMapMemory", "vkGetBufferDeviceAddress", "vkCreateShaderModule", "vkCreatePipelineLayout",
		"vkCreateComputePipelines", "vkCreateCommandPool", "vkAllocateCommandBuffers", "vkBeginCommandBuffer", "vkEndCommandBuffer",
		"vkCmdBindPipeline", "vkCmdPushConstants", "vkCmdDispatch", "vkCmdPipelineBarrier", "vkCmdCopyBuffer", "vkQueueSubmit",
		"vkQueueWaitIdle", "vkCreateAccelerationStructureKHR", "vkGetAccelerationStructureBuildSizesKHR",
		"vkCmdBuildAccelerationStructuresKHR", "vkGetAccelerationStructureDeviceAddressKHR", "vkDestroyDevice", "vkDeviceWaitIdle",
	); err != nil {
		return err
	}
	handle := new(uintptr)
	d.call("vkGetDeviceQueue", d.device, d.family, 0, handle)
	d.queue = *handle

	// Read the memory types.
	memory := make([]uint32, memoryPropertiesSize/4)
	d.call("vkGetPhysicalDeviceMemoryProperties", d.physical, &memory[0])
	for i := range int(memory[0]) {
		d.memory = append(d.memory, memory[1+2*i])
	}

	// Create the pool commands are allocated from.
	type commandPoolCreateInfo struct {
		kind   uint32
		next   unsafe.Pointer
		flags  uint32
		family uint32
	}
	pool := new(uint64)
	poolInfo := &commandPoolCreateInfo{kind: typeCommandPoolCreateInfo, flags: 2, family: d.family}
	if err := d.check("vkCreateCommandPool", d.device, poolInfo, 0, pool); err != nil {
		return err
	}

	// Allocate the command buffer every job reuses.
	type commandBufferAllocateInfo struct {
		kind  uint32
		next  unsafe.Pointer
		pool  uint64
		level uint32
		count uint32
	}
	command := new(uintptr)
	allocate := &commandBufferAllocateInfo{kind: typeCommandBufferAllocate, pool: *pool, count: 1}
	if err := d.check("vkAllocateCommandBuffers", d.device, allocate, command); err != nil {
		return err
	}
	d.command = *command

	// Create the layout: push constants and nothing else.
	type pushRange struct{ stages, offset, size uint32 }
	type pipelineLayoutCreateInfo struct {
		kind      uint32
		next      unsafe.Pointer
		flags     uint32
		setCount  uint32
		sets      unsafe.Pointer
		pushCount uint32
		pushes    *pushRange
	}
	push := &pushRange{stages: stageCompute, size: maxPushConstants}
	layoutInfo := &pipelineLayoutCreateInfo{kind: typePipelineLayoutInfo, pushCount: 1, pushes: push}
	layout := new(uint64)
	if err := d.check("vkCreatePipelineLayout", d.device, layoutInfo, 0, layout); err != nil {
		return err
	}
	d.layout = *layout
	return nil
}

// Close waits for the GPU and releases the device with everything made on it.
func (d *Device) Close() {
	d.call("vkDeviceWaitIdle", d.device)
	d.call("vkDestroyDevice", d.device, 0)
}
