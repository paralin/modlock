package vulkan

import (
	"unsafe"

	"github.com/pkg/errors"
)

// open creates the logical device, its queue, its command buffer and the
// pipeline layout every shader shares.
func (d *Device) open() error {
	// Each step uses what those before it left in d.
	for _, step := range []func() error{d.findQueue, d.create, d.resolve, d.createCommand, d.createLayout} {
		if err := step(); err != nil {
			return err
		}
	}

	// Take the queue and learn what memory there is.
	queue := new(uintptr)
	call(d.vk.getDeviceQueue, d.device, d.family, 0, queue)
	d.queue = *queue
	memory := make([]uint32, memoryPropertiesSize/4)
	call(d.vk.physicalDeviceMemory, d.physical, &memory[0])
	for i := range int(memory[0]) {
		d.memory = append(d.memory, memoryType{flags: memory[1+2*i]})
	}
	return nil
}

// findQueue finds a queue family that computes.
func (d *Device) findQueue() error {
	// List the families.
	count := new(uint32)
	call(d.vk.physicalDeviceQueues, d.physical, count, 0)
	families := make([]uint32, int(*count)*queueFamilyPropertiesSize/4)
	call(d.vk.physicalDeviceQueues, d.physical, count, &families[0])

	// Take the first with the compute bit.
	for i := range *count {
		if families[int(i)*queueFamilyPropertiesSize/4]&2 != 0 {
			d.family = i
			return nil
		}
	}
	return errors.New("no compute queue")
}

// create creates the logical device with one queue and the features the
// shaders use.
func (d *Device) create() error {
	// Chain the features.
	ray := &rayQueryFeatures{kind: typeRayQueryFeatures, rayQuery: bool32}
	structures := &structureFeatures{kind: typeStructureFeatures, next: unsafe.Pointer(ray)}
	structures.features[0] = bool32
	twelve := &features12{kind: typeFeatures12, next: unsafe.Pointer(structures)}
	twelve.features[featureScalarLayout] = bool32
	twelve.features[featureBufferAddress] = bool32
	core := &features2{kind: typeFeatures2, next: unsafe.Pointer(twelve)}
	core.features[featureInt64] = bool32

	// Describe the device.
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

	// Create it.
	device := new(uintptr)
	if err := check("vkCreateDevice", d.vk.createDevice, d.physical, info, 0, device); err != nil {
		return err
	}
	d.device = *device
	return nil
}

// resolve finds the device's entry points.
func (d *Device) resolve() error {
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
	return nil
}

// createCommand creates the command buffer every job reuses.
func (d *Device) createCommand() error {
	// Make the pool it comes from.
	type commandPoolCreateInfo struct {
		kind   uint32
		next   unsafe.Pointer
		flags  uint32
		family uint32
	}
	pool := new(uint64)
	poolInfo := &commandPoolCreateInfo{kind: typeCommandPoolCreateInfo, flags: 2, family: d.family}
	if err := check("vkCreateCommandPool", d.vk.createCommandPool, d.device, poolInfo, 0, pool); err != nil {
		return err
	}

	// Allocate it.
	type commandBufferAllocateInfo struct {
		kind  uint32
		next  unsafe.Pointer
		pool  uint64
		level uint32
		count uint32
	}
	command := new(uintptr)
	allocate := &commandBufferAllocateInfo{kind: typeCommandBufferAllocate, pool: *pool, count: 1}
	if err := check("vkAllocateCommandBuffers", d.vk.allocateCommandBuffers, d.device, allocate, command); err != nil {
		return err
	}
	d.command = *command
	return nil
}

// createLayout creates the layout every shader shares: push constants and
// nothing else.
func (d *Device) createLayout() error {
	// Give the compute stage the whole range.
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
