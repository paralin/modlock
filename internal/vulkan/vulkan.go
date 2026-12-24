// Package vulkan runs compute shaders that trace rays on the GPU, through the
// system's Vulkan loader and without cgo.
//
// It covers only what a compute job needs: one device and queue, buffers a
// shader reaches by address, triangle acceleration structures, and dispatches
// that wait for the GPU. A shader takes no descriptors; its push constants
// carry the addresses of the buffers it reads and writes.
package vulkan

import (
	"bytes"
	"reflect"
	"runtime"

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
	bool32                      = uint32(1) // VK_TRUE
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

// commands are the Vulkan entry points resolved so far, by name.
type commands map[string]uintptr

// resolve asks get, a vkGet*ProcAddr, for the commands named. source names
// what lacks one in the error.
func (c commands) resolve(source string, get, owner uintptr, names ...string) error {
	for _, name := range names {
		fn := invoke(get, owner, cstring(name))
		if fn == 0 {
			return errors.Errorf("%s has no %s", source, name)
		}
		c[name] = fn
	}
	return nil
}

// call runs a resolved command. Its arguments are those of invoke.
func (c commands) call(name string, args ...any) uintptr {
	fn := c[name]
	if fn == 0 {
		panic("vulkan: " + name + " was not resolved")
	}
	return invoke(fn, args...)
}

// check runs a command that returns a VkResult and names it in any error.
func (c commands) check(name string, args ...any) error {
	if result := int32(c.call(name, args...)); result < 0 {
		return errors.Errorf("%s failed with Vulkan error %d", name, result)
	}
	return nil
}

// invoke runs the function at an address. An argument is a number, a handle,
// nil or a pointer; memory a pointer reaches stays in place and alive until the
// function returns.
func invoke(fn uintptr, args ...any) uintptr {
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

// cstring returns text as a null terminated string.
func cstring(text string) *byte { return &append([]byte(text), 0)[0] }

// text returns the string a null terminated field holds.
func text(field []byte) string {
	name, _, _ := bytes.Cut(field, []byte{0})
	return string(name)
}
