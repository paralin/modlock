package vulkan

import (
	"unsafe"

	"github.com/pkg/errors"
)

// Shader is a compute shader ready to dispatch.
type Shader struct {
	device   *Device
	pipeline uint64
}

// Shader builds a compute shader from its SPIR-V words.
func (d *Device) Shader(code []byte) (*Shader, error) {
	// Load the module.
	type moduleCreateInfo struct {
		kind  uint32
		next  unsafe.Pointer
		flags uint32
		size  uint64
		code  *uint32
	}
	if len(code) == 0 || len(code)%4 != 0 {
		return nil, errors.New("shader code is not whole SPIR-V words")
	}
	words := make([]uint32, len(code)/4)
	copy(unsafe.Slice((*byte)(unsafe.Pointer(&words[0])), len(code)), code)
	module := new(uint64)
	info := &moduleCreateInfo{kind: typeShaderModuleCreateInfo, size: uint64(len(code)), code: &words[0]}
	if err := check("vkCreateShaderModule", d.vk.createShaderModule, d.device, info, 0, module); err != nil {
		return nil, err
	}

	// Build the pipeline.
	type stageCreateInfo struct {
		kind           uint32
		next           unsafe.Pointer
		flags          uint32
		stage          uint32
		module         uint64
		name           *byte
		specialization unsafe.Pointer
	}
	type pipelineCreateInfo struct {
		kind      uint32
		next      unsafe.Pointer
		flags     uint32
		stage     stageCreateInfo
		layout    uint64
		base      uint64
		baseIndex int32
	}
	name := cstring("main")
	pipeline := &pipelineCreateInfo{
		kind:   typeComputePipelineInfo,
		stage:  stageCreateInfo{kind: typeShaderStageCreateInfo, stage: stageCompute, module: *module, name: name},
		layout: d.layout,
	}
	handle := new(uint64)
	if err := check("vkCreateComputePipelines", d.vk.createComputePipelines, d.device, 0, 1, pipeline, 0, handle); err != nil {
		return nil, err
	}
	return &Shader{device: d, pipeline: *handle}, nil
}

// Run dispatches groups workgroups with the push constants given, a structure
// of at most 128 bytes, and waits for them.
func Run[T any](s *Shader, constants *T, groups int) error {
	// Refuse constants the layout cannot hold.
	size := int(unsafe.Sizeof(*constants))
	if size > maxPushConstants {
		return errors.Errorf("push constants of %d bytes exceed %d", size, maxPushConstants)
	}
	d := s.device
	return d.run(func(command uintptr) {
		call(d.vk.bindPipeline, command, 1, s.pipeline)
		call(d.vk.pushConstants, command, d.layout, stageCompute, 0, size, constants)
		call(d.vk.dispatch, command, groups, 1, 1)
	})
}

// run records commands, submits them and waits for the GPU, with a barrier
// first so they see everything earlier jobs wrote.
func (d *Device) run(record func(command uintptr)) error {
	// Begin and make earlier writes visible.
	type beginInfo struct {
		kind        uint32
		next        unsafe.Pointer
		flags       uint32
		inheritance unsafe.Pointer
	}
	type memoryBarrier struct {
		kind     uint32
		next     unsafe.Pointer
		from, to uint32
	}
	begin := &beginInfo{kind: typeCommandBufferBegin, flags: 1}
	if err := check("vkBeginCommandBuffer", d.vk.beginCommandBuffer, d.command, begin); err != nil {
		return err
	}
	const stages = pipelineStageCompute | pipelineStageTransfer | pipelineStageBuild
	barrier := &memoryBarrier{kind: typeMemoryBarrier, from: accessAll, to: accessAll}
	call(d.vk.pipelineBarrier, d.command, stages, stages, 0, 1, barrier, 0, 0, 0, 0)

	// Record, then submit and wait.
	record(d.command)
	if err := check("vkEndCommandBuffer", d.vk.endCommandBuffer, d.command); err != nil {
		return err
	}
	type submitInfo struct {
		kind         uint32
		next         unsafe.Pointer
		waitCount    uint32
		waits        unsafe.Pointer
		waitStages   unsafe.Pointer
		commandCount uint32
		commands     *uintptr
		signalCount  uint32
		signals      unsafe.Pointer
	}
	submit := &submitInfo{kind: typeSubmitInfo, commandCount: 1, commands: &d.command}
	if err := check("vkQueueSubmit", d.vk.queueSubmit, d.queue, 1, submit, 0); err != nil {
		return err
	}
	return check("vkQueueWaitIdle", d.vk.queueWaitIdle, d.queue)
}
