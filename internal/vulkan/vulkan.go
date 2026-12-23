// Package vulkan runs compute shaders that trace rays on the GPU, through the
// system's Vulkan loader and without cgo.
//
// It covers only what a compute job needs: one device and queue, buffers a
// shader reaches by address, triangle acceleration structures, and dispatches
// that wait for the GPU. A shader takes no descriptors; its push constants
// carry the addresses of the buffers it reads and writes.
package vulkan

import (
	"reflect"
	"runtime"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/pkg/errors"
)

// The structure types and flag values this package passes to Vulkan.
const (
	typeApplicationInfo         = 0
	typeInstanceCreateInfo      = 1
	typeDeviceQueueCreateInfo   = 2
	typeDeviceCreateInfo        = 3
	typeSubmitInfo              = 4
	typeMemoryAllocateInfo      = 5
	typeBufferCreateInfo        = 12
	typeShaderModuleCreateInfo  = 16
	typeShaderStageCreateInfo   = 18
	typeComputePipelineInfo     = 29
	typePipelineLayoutInfo      = 30
	typeCommandPoolCreateInfo   = 39
	typeCommandBufferAllocate   = 40
	typeCommandBufferBegin      = 42
	typeMemoryBarrier           = 46
	typeFeatures12              = 51
	typeFeatures2               = 1000059000
	typeMemoryAllocateFlags     = 1000060000
	typeBufferDeviceAddress     = 1000244001
	typeBuildGeometry           = 1000150000
	typeStructureDeviceAddress  = 1000150002
	typeTrianglesData           = 1000150005
	typeGeometry                = 1000150006
	typeStructureFeatures       = 1000150013
	typeStructureCreate         = 1000150017
	typeBuildSizes              = 1000150020
	typeInstancesData           = 1000150004
	typeRayQueryFeatures        = 1000348013
	stageCompute                = 0x20
	usageTransferSource         = 0x1
	usageTransferTarget         = 0x2
	usageStorage                = 0x20
	usageAddress                = 0x20000
	usageBuildInput             = 0x80000
	usageStructure              = 0x100000
	memoryDeviceLocal           = 1
	memoryHostVisible           = 2
	memoryHostCoherent          = 4
	memoryHostCached            = 8
	pipelineStageCompute        = 0x800
	pipelineStageTransfer       = 0x1000
	pipelineStageBuild          = 0x2000000
	accessAll                   = 0x8000 | 0x10000 // MEMORY_READ | MEMORY_WRITE
	apiVersion12                = 1<<22 | 2<<12
	wholeSize                   = ^uint64(0)
	formatR32G32B32             = 106
	indexNone                   = 1000165000
	buildPreferFastTrace        = 0x4
	buildAllowCompaction        = 0x2
	geometryTriangles           = 0
	geometryInstances           = 2
	instanceNoCull              = 0x1
	deviceTypeCPU               = 4
	deviceTypeDiscrete          = 2
	maxPushConstants            = 128
	deviceNameOffset            = 20
	devicePropertiesSize        = 1024
	memoryPropertiesSize        = 528
	queueFamilyPropertiesSize   = 24
	extensionPropertiesSize     = 260
	extensionAccelStructure     = "VK_KHR_acceleration_structure"
	extensionRayQuery           = "VK_KHR_ray_query"
	extensionDeferredOperations = "VK_KHR_deferred_host_operations"
)

// commands are the Vulkan entry points, resolved once per instance or device.
type commands struct {
	createInstance, enumeratePhysicalDevices, physicalDeviceProperties,
	physicalDeviceMemory, physicalDeviceQueues, enumerateDeviceExtensions,
	physicalDeviceFeatures2, createDevice, deviceProc uintptr

	getDeviceQueue, createBuffer, destroyBuffer, bufferMemoryRequirements,
	allocateMemory, freeMemory, bindBufferMemory, mapMemory, bufferAddress,
	createShaderModule, createPipelineLayout, createComputePipelines,
	createCommandPool, allocateCommandBuffers, beginCommandBuffer,
	endCommandBuffer, bindPipeline, pushConstants, dispatch, pipelineBarrier,
	copyBuffer, queueSubmit, queueWaitIdle, createStructure, structureSizes,
	buildStructures, structureAddress, destroyDevice, deviceWaitIdle uintptr
}

// Device is one GPU, its compute queue and the command buffer jobs run in. It
// is not safe for concurrent use.
type Device struct {
	// Name is the GPU's name as its driver reports it.
	Name string

	vk       commands
	physical uintptr
	device   uintptr
	queue    uintptr
	family   uint32
	command  uintptr
	layout   uint64
	memory   []memoryType
}

// memoryType is one kind of memory a device allocates from.
type memoryType struct{ flags uint32 }

// call runs a Vulkan command. An argument is a number, a handle, nil or a
// pointer; memory a pointer reaches stays in place and alive until the
// command returns.
func call(fn uintptr, args ...any) uintptr {
	// Hold what the pointers name.
	var pin runtime.Pinner
	defer pin.Unpin()

	// Turn each argument into the machine word the command reads.
	words := make([]uintptr, len(args))
	for i, arg := range args {
		switch value := reflect.ValueOf(arg); value.Kind() {
		case reflect.Invalid:
		case reflect.Pointer, reflect.UnsafePointer:
			if !value.IsNil() {
				pin.Pin(arg)
				words[i] = value.Pointer()
			}
		case reflect.Int:
			words[i] = uintptr(value.Int())
		default:
			words[i] = uintptr(value.Uint())
		}
	}
	result, _, _ := purego.SyscallN(fn, words...)
	return result
}

// check runs a command that returns a VkResult and names it in any error.
func check(name string, fn uintptr, args ...any) error {
	if result := int32(call(fn, args...)); result < 0 {
		return errors.Errorf("%s failed with Vulkan error %d", name, result)
	}
	return nil
}

// cstring returns text as a null terminated string.
func cstring(text string) *byte { return &append([]byte(text), 0)[0] }

// bool32 is Vulkan's true.
const bool32 uint32 = 1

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
	// Load the entry points that need no instance.
	proc, err := loader()
	if err != nil {
		return nil, err
	}
	d := &Device{}
	resolve := func(owner uintptr, get uintptr, name string) uintptr {
		return call(get, owner, cstring(name))
	}
	d.vk.createInstance = resolve(0, proc, "vkCreateInstance")
	if d.vk.createInstance == 0 {
		return nil, errors.New("the Vulkan loader has no vkCreateInstance")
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
	if err := check("vkCreateInstance", d.vk.createInstance, info, 0, instance); err != nil {
		return nil, err
	}

	// Resolve the instance's entry points.
	for name, fn := range map[string]*uintptr{
		"vkEnumeratePhysicalDevices":               &d.vk.enumeratePhysicalDevices,
		"vkGetPhysicalDeviceProperties":            &d.vk.physicalDeviceProperties,
		"vkGetPhysicalDeviceMemoryProperties":      &d.vk.physicalDeviceMemory,
		"vkGetPhysicalDeviceQueueFamilyProperties": &d.vk.physicalDeviceQueues,
		"vkEnumerateDeviceExtensionProperties":     &d.vk.enumerateDeviceExtensions,
		"vkGetPhysicalDeviceFeatures2":             &d.vk.physicalDeviceFeatures2,
		"vkCreateDevice":                           &d.vk.createDevice,
		"vkGetDeviceProcAddr":                      &d.vk.deviceProc,
	} {
		if *fn = resolve(*instance, proc, name); *fn == 0 {
			return nil, errors.Errorf("the Vulkan loader has no %s", name)
		}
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

// pick chooses the physical device that can trace rays and ranks highest.
func (d *Device) pick(instance uintptr, match string) error {
	// List the devices.
	count := new(uint32)
	if err := check("vkEnumeratePhysicalDevices", d.vk.enumeratePhysicalDevices, instance, count, 0); err != nil {
		return err
	}
	if *count == 0 {
		return errors.New("no Vulkan device found")
	}
	devices := make([]uintptr, *count)
	if err := check("vkEnumeratePhysicalDevices", d.vk.enumeratePhysicalDevices, instance, count, &devices[0]); err != nil {
		return err
	}

	// Rank each that has the ray tracing extensions.
	best := 0
	for _, device := range devices[:*count] {
		// Read its name and type.
		properties := make([]uint64, devicePropertiesSize/8)
		call(d.vk.physicalDeviceProperties, device, &properties[0])
		raw := unsafe.Slice((*byte)(unsafe.Pointer(&properties[0])), devicePropertiesSize)
		kind := *(*uint32)(unsafe.Pointer(&raw[16]))
		name := text(raw[deviceNameOffset : deviceNameOffset+256])
		if !d.traces(device) || !contains(name, match) {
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
	call(d.vk.enumerateDeviceExtensions, device, 0, count, 0)
	if *count == 0 {
		return false
	}
	raw := make([]byte, int(*count)*extensionPropertiesSize)
	call(d.vk.enumerateDeviceExtensions, device, 0, count, &raw[0])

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
	call(d.vk.physicalDeviceQueues, d.physical, count, 0)
	families := make([]uint32, int(*count)*queueFamilyPropertiesSize/4)
	call(d.vk.physicalDeviceQueues, d.physical, count, &families[0])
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

	// Create the device with one queue.
	type queueCreateInfo struct {
		kind       uint32
		next       unsafe.Pointer
		flags      uint32
		family     uint32
		count      uint32
		priorities *float32
	}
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
	priority := new(float32)
	*priority = 1
	queue := &queueCreateInfo{kind: typeDeviceQueueCreateInfo, family: d.family, count: 1, priorities: priority}
	extensions := []*byte{cstring(extensionAccelStructure), cstring(extensionRayQuery), cstring(extensionDeferredOperations)}
	info := &deviceCreateInfo{
		kind: typeDeviceCreateInfo, next: unsafe.Pointer(core), queueCount: 1, queues: queue,
		extensionCount: uint32(len(extensions)), extensions: &extensions[0],
	}
	device := new(uintptr)
	if err := check("vkCreateDevice", d.vk.createDevice, d.physical, info, 0, device); err != nil {
		return err
	}
	d.device = *device

	// Resolve the device's entry points.
	for name, fn := range map[string]*uintptr{
		"vkGetDeviceQueue":                           &d.vk.getDeviceQueue,
		"vkCreateBuffer":                             &d.vk.createBuffer,
		"vkDestroyBuffer":                            &d.vk.destroyBuffer,
		"vkGetBufferMemoryRequirements":              &d.vk.bufferMemoryRequirements,
		"vkAllocateMemory":                           &d.vk.allocateMemory,
		"vkFreeMemory":                               &d.vk.freeMemory,
		"vkBindBufferMemory":                         &d.vk.bindBufferMemory,
		"vkMapMemory":                                &d.vk.mapMemory,
		"vkGetBufferDeviceAddress":                   &d.vk.bufferAddress,
		"vkCreateShaderModule":                       &d.vk.createShaderModule,
		"vkCreatePipelineLayout":                     &d.vk.createPipelineLayout,
		"vkCreateComputePipelines":                   &d.vk.createComputePipelines,
		"vkCreateCommandPool":                        &d.vk.createCommandPool,
		"vkAllocateCommandBuffers":                   &d.vk.allocateCommandBuffers,
		"vkBeginCommandBuffer":                       &d.vk.beginCommandBuffer,
		"vkEndCommandBuffer":                         &d.vk.endCommandBuffer,
		"vkCmdBindPipeline":                          &d.vk.bindPipeline,
		"vkCmdPushConstants":                         &d.vk.pushConstants,
		"vkCmdDispatch":                              &d.vk.dispatch,
		"vkCmdPipelineBarrier":                       &d.vk.pipelineBarrier,
		"vkCmdCopyBuffer":                            &d.vk.copyBuffer,
		"vkQueueSubmit":                              &d.vk.queueSubmit,
		"vkQueueWaitIdle":                            &d.vk.queueWaitIdle,
		"vkCreateAccelerationStructureKHR":           &d.vk.createStructure,
		"vkGetAccelerationStructureBuildSizesKHR":    &d.vk.structureSizes,
		"vkCmdBuildAccelerationStructuresKHR":        &d.vk.buildStructures,
		"vkGetAccelerationStructureDeviceAddressKHR": &d.vk.structureAddress,
		"vkDestroyDevice":                            &d.vk.destroyDevice,
		"vkDeviceWaitIdle":                           &d.vk.deviceWaitIdle,
	} {
		if *fn = call(d.vk.deviceProc, d.device, cstring(name)); *fn == 0 {
			return errors.Errorf("the driver has no %s", name)
		}
	}
	handle := new(uintptr)
	call(d.vk.getDeviceQueue, d.device, d.family, 0, handle)
	d.queue = *handle

	// Read the memory types.
	memory := make([]uint32, memoryPropertiesSize/4)
	call(d.vk.physicalDeviceMemory, d.physical, &memory[0])
	for i := range int(memory[0]) {
		d.memory = append(d.memory, memoryType{flags: memory[1+2*i]})
	}

	// Create the command buffer every job reuses.
	type commandPoolCreateInfo struct {
		kind   uint32
		next   unsafe.Pointer
		flags  uint32
		family uint32
	}
	type commandBufferAllocateInfo struct {
		kind  uint32
		next  unsafe.Pointer
		pool  uint64
		level uint32
		count uint32
	}
	pool := new(uint64)
	poolInfo := &commandPoolCreateInfo{kind: typeCommandPoolCreateInfo, flags: 2, family: d.family}
	if err := check("vkCreateCommandPool", d.vk.createCommandPool, d.device, poolInfo, 0, pool); err != nil {
		return err
	}
	command := new(uintptr)
	allocate := &commandBufferAllocateInfo{kind: typeCommandBufferAllocate, pool: *pool, count: 1}
	if err := check("vkAllocateCommandBuffers", d.vk.allocateCommandBuffers, d.device, allocate, command); err != nil {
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
	if err := check("vkCreatePipelineLayout", d.vk.createPipelineLayout, d.device, layoutInfo, 0, layout); err != nil {
		return err
	}
	d.layout = *layout
	return nil
}

// Close waits for the GPU and releases the device with everything made on it.
func (d *Device) Close() {
	call(d.vk.deviceWaitIdle, d.device)
	call(d.vk.destroyDevice, d.device, 0)
}

// text returns the string a null terminated field holds.
func text(field []byte) string {
	for i, c := range field {
		if c == 0 {
			return string(field[:i])
		}
	}
	return string(field)
}
