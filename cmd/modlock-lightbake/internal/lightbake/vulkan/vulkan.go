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
	// RayQuery reports whether the device traces rays with hardware ray queries
	// rather than the compute BVH fallback.
	RayQuery bool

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

// Open finds the fastest GPU that can trace rays, preferring a discrete GPU
// with hardware ray queries, then a compute GPU, and a software device only
// when it is named or nothing else is available.
func Open(match string) (*Device, error) {
	return OpenMode(match, false)
}

// OpenMode opens a Vulkan device like Open. When forceBVH is true, hardware
// ray queries are left off so the baker traces rays through its compute BVH.
func OpenMode(match string, forceBVH bool) (*Device, error) {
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
	if err := d.pick(instance, match, forceBVH); err != nil {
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
func (d *Device) pick(instance uintptr, match string, forceBVH bool) error {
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

	// Rank each device: discrete RT > other RT > discrete compute > other
	// compute > software CPU.
	best := 0
	for _, device := range devices[:*count] {
		// Read its API version, type and name.
		properties := make([]uint64, devicePropertiesSize/8)
		call(d.vk.physicalDeviceProperties, device, &properties[0])
		raw := unsafe.Slice((*byte)(unsafe.Pointer(&properties[0])), devicePropertiesSize)
		apiVersion := *(*uint32)(unsafe.Pointer(&raw[0]))
		kind := *(*uint32)(unsafe.Pointer(&raw[16]))
		name := text(raw[deviceNameOffset : deviceNameOffset+256])
		if apiVersion < apiVersion12 || !contains(name, match) {
			continue
		}
		hasRT := !forceBVH && d.traces(device)
		if !hasRT && !d.computes(device) {
			continue
		}

		var rank int
		switch {
		case kind == deviceTypeDiscrete && hasRT:
			rank = 6
		case kind != deviceTypeCPU && hasRT:
			rank = 5
		case kind == deviceTypeDiscrete:
			rank = 4
		case kind != deviceTypeCPU:
			rank = 3
		case hasRT:
			rank = 2
		default:
			rank = 1
		}
		if rank > best {
			best, d.physical, d.Name, d.RayQuery = rank, device, name, hasRT
		}
	}
	if best == 0 {
		return errors.New("no Vulkan 1.2 device here can trace rays")
	}
	return nil
}

// computes reports whether a physical device supports the Vulkan 1.2 compute
// features the BVH shaders need: 64-bit integers, scalar block layout and
// buffer device addresses.
func (d *Device) computes(device uintptr) bool {
	twelve := &features12{kind: typeFeatures12}
	core := &features2{kind: typeFeatures2, next: unsafe.Pointer(twelve)}
	call(d.vk.physicalDeviceFeatures2, device, core)
	return core.features[featureInt64] != 0 &&
		twelve.features[featureScalarLayout] != 0 &&
		twelve.features[featureBufferAddress] != 0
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
