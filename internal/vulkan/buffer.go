package vulkan

import (
	"slices"
	"unsafe"

	"github.com/pkg/errors"
)

// Buffer is a block of GPU memory a shader reaches by its address.
type Buffer struct {
	// Address is where shaders find the buffer.
	Address uint64
	// Size is the buffer's length in bytes.
	Size int

	device *Device
	buffer uint64
	memory uint64
	mapped unsafe.Pointer
}

// Location says which memory a buffer lives in.
type Location int

const (
	// OnDevice is the GPU's own memory, which the program cannot read.
	OnDevice Location = iota
	// Upload is program memory the GPU reads, for sending data.
	Upload
	// Readback is program memory the GPU writes, cached for reading results.
	Readback
)

// Buffer allocates size bytes in the given memory.
func (d *Device) Buffer(size int, where Location) (*Buffer, error) {
	return d.buffer(size, where, usageStorage|usageAddress|usageTransferSource|usageTransferTarget|usageBuildInput)
}

// buffer allocates size bytes for the usages given.
func (d *Device) buffer(size int, where Location, usage uint32) (*Buffer, error) {
	b := &Buffer{Size: size, device: d}
	if err := b.allocate(where, usage); err != nil {
		b.Free()
		return nil, err
	}
	return b, nil
}

// allocate creates the buffer and binds memory of its own to it. A buffer that
// fails partway still needs Free.
func (b *Buffer) allocate(where Location, usage uint32) error {
	// Create the buffer.
	type bufferCreateInfo struct {
		kind        uint32
		next        unsafe.Pointer
		flags       uint32
		size        uint64
		usage       uint32
		sharing     uint32
		familyCount uint32
		families    unsafe.Pointer
	}
	d, handle := b.device, new(uint64)
	info := &bufferCreateInfo{kind: typeBufferCreateInfo, size: uint64(max(b.Size, 16)), usage: usage}
	if err := d.check("vkCreateBuffer", d.device, info, 0, handle); err != nil {
		return err
	}
	b.buffer = *handle

	// Pick a type of memory that suits it.
	type requirements struct {
		size, alignment uint64
		types           uint32
	}
	needs := new(requirements)
	d.call("vkGetBufferMemoryRequirements", d.device, b.buffer, needs)
	index := d.memoryType(needs.types, where)
	if index < 0 {
		return errors.New("no memory type fits a buffer")
	}

	// Allocate it, with an address shaders can use.
	type allocateFlags struct {
		kind  uint32
		next  unsafe.Pointer
		flags uint32
		mask  uint32
	}
	type allocateInfo struct {
		kind      uint32
		next      unsafe.Pointer
		size      uint64
		kindIndex uint32
	}
	flags := &allocateFlags{kind: typeMemoryAllocateFlags, flags: 2}
	allocate := &allocateInfo{kind: typeMemoryAllocateInfo, next: unsafe.Pointer(flags), size: needs.size, kindIndex: uint32(index)}
	if err := d.check("vkAllocateMemory", d.device, allocate, 0, handle); err != nil {
		return errors.Wrapf(err, "allocate %d MB", b.Size>>20)
	}
	b.memory = *handle

	// Bind it and find its address.
	if err := d.check("vkBindBufferMemory", d.device, b.buffer, b.memory, 0); err != nil {
		return err
	}
	type addressInfo struct {
		kind   uint32
		next   unsafe.Pointer
		buffer uint64
	}
	address := &addressInfo{kind: typeBufferDeviceAddress, buffer: b.buffer}
	b.Address = uint64(d.call("vkGetBufferDeviceAddress", d.device, address))

	// Map memory the program can see.
	if where == OnDevice {
		return nil
	}
	mapped := new(unsafe.Pointer)
	if err := d.check("vkMapMemory", d.device, b.memory, 0, wholeSize, 0, mapped); err != nil {
		return err
	}
	b.mapped = *mapped
	return nil
}

// memoryType returns the first of the allowed memory types that suits where, or
// -1. Readback memory goes without the cached flag when a driver lacks it.
func (d *Device) memoryType(allowed uint32, where Location) int {
	wanted := map[Location]uint32{
		OnDevice: memoryDeviceLocal,
		Upload:   memoryHostVisible | memoryHostCoherent,
		Readback: memoryHostVisible | memoryHostCoherent | memoryHostCached,
	}[where]
	for _, flags := range []uint32{wanted, wanted &^ memoryHostCached} {
		for i, kind := range d.memory {
			if allowed>>i&1 != 0 && kind&flags == flags {
				return i
			}
		}
	}
	return -1
}

// Free releases the buffer.
func (b *Buffer) Free() {
	if b == nil || b.buffer == 0 {
		return
	}
	b.device.call("vkDestroyBuffer", b.device.device, b.buffer, 0)
	b.device.call("vkFreeMemory", b.device.device, b.memory, 0)
	b.buffer = 0
}

// View returns a mapped buffer's memory as a slice of T.
func View[T any](b *Buffer) []T {
	var one T
	return unsafe.Slice((*T)(b.mapped), b.Size/int(unsafe.Sizeof(one)))
}

// Send returns a new buffer on the device holding data.
func Send[T any](d *Device, data []T) (*Buffer, error) {
	// Fill an upload buffer.
	var one T
	size := len(data) * int(unsafe.Sizeof(one))
	staging, err := d.Buffer(size, Upload)
	if err != nil {
		return nil, err
	}
	defer staging.Free()
	copy(View[T](staging), data)

	// Copy it over.
	b, err := d.Buffer(size, OnDevice)
	if err != nil {
		return nil, err
	}
	if err := d.copy(b, staging, size); err != nil {
		b.Free()
		return nil, err
	}
	return b, nil
}

// Receive returns a buffer's contents as a slice of T.
func Receive[T any](d *Device, b *Buffer) ([]T, error) {
	// Copy it into memory the program can read.
	staging, err := d.Buffer(b.Size, Readback)
	if err != nil {
		return nil, err
	}
	defer staging.Free()
	if err := d.copy(staging, b, b.Size); err != nil {
		return nil, err
	}

	// Keep a copy past the staging buffer.
	return slices.Clone(View[T](staging)), nil
}

// copy copies size bytes between buffers and waits for it.
func (d *Device) copy(to, from *Buffer, size int) error {
	if size == 0 {
		return nil
	}
	region := &[3]uint64{0, 0, uint64(size)}
	return d.run(func(command uintptr) {
		d.call("vkCmdCopyBuffer", command, from.buffer, to.buffer, 1, region)
	})
}
