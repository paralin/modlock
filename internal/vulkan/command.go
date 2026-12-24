package vulkan

import (
	"reflect"
	"runtime"

	"github.com/ebitengine/purego"
	"github.com/pkg/errors"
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

// text returns the string a null terminated field holds.
func text(field []byte) string {
	for i, c := range field {
		if c == 0 {
			return string(field[:i])
		}
	}
	return string(field)
}
