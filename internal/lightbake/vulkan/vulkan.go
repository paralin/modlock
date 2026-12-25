// Package vulkan runs compute shaders that trace rays on the GPU, through the
// system's Vulkan loader and without cgo.
//
// It covers only what a compute job needs: one device and queue, buffers a
// shader reaches by address, triangle acceleration structures, and dispatches
// that wait for the GPU. A shader takes no descriptors; its push constants
// carry the addresses of the buffers it reads and writes.
package vulkan

import (
	"strings"
	"unsafe"

	"github.com/pkg/errors"
)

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

// Open finds the fastest GPU that can trace rays, preferring a discrete one,
// whose name contains match when it is not empty. A software device is chosen
// only when it is named or nothing else can trace rays.
func Open(match string) (*Device, error) {
	// Create an instance through the system's loader.
	proc, err := loader()
	if err != nil {
		return nil, err
	}
	d := &Device{}
	instance, err := d.instance(proc)
	if err != nil {
		return nil, err
	}

	// Pick the best device, then open it.
	if err := d.pick(instance, match); err != nil {
		return nil, err
	}
	if err := d.open(); err != nil {
		return nil, errors.Wrap(err, d.Name)
	}
	return d, nil
}

// instance creates a Vulkan instance and finds its entry points through the
// loader's proc.
func (d *Device) instance(proc uintptr) (uintptr, error) {
	// Find the one entry point that needs no instance.
	d.vk.createInstance = call(proc, 0, cstring("vkCreateInstance"))
	if d.vk.createInstance == 0 {
		return 0, errors.New("the Vulkan loader has no vkCreateInstance")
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
		return 0, err
	}

	// Find the instance's entry points.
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
		if *fn = call(proc, *instance, cstring(name)); *fn == 0 {
			return 0, errors.Errorf("the Vulkan loader has no %s", name)
		}
	}
	return *instance, nil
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

// contains reports whether name holds match, ignoring case.
func contains(name, match string) bool {
	return strings.Contains(strings.ToLower(name), strings.ToLower(match))
}

// Close waits for the GPU and releases the device with everything made on it.
func (d *Device) Close() {
	call(d.vk.deviceWaitIdle, d.device)
	call(d.vk.destroyDevice, d.device, 0)
}
