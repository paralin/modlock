package vulkan

import (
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
	// Create the buffer and give it memory.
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
	info := &bufferCreateInfo{kind: typeBufferCreateInfo, size: uint64(max(size, 16)), usage: usage}
	handle := new(uint64)
	if err := check("vkCreateBuffer", d.vk.createBuffer, d.device, info, 0, handle); err != nil {
		return nil, err
	}
	b := &Buffer{Size: size, device: d, buffer: *handle}
	if err := b.allocate(where); err != nil {
		return nil, err
	}

	// Ask for the address shaders reach it by.
	type addressInfo struct {
		kind   uint32
		next   unsafe.Pointer
		buffer uint64
	}
	address := &addressInfo{kind: typeBufferDeviceAddress, buffer: b.buffer}
	b.Address = uint64(call(d.vk.bufferAddress, d.device, address))

	// Map memory the program can see.
	if where != OnDevice {
		mapped := new(unsafe.Pointer)
		if err := check("vkMapMemory", d.vk.mapMemory, d.device, b.memory, 0, wholeSize, 0, mapped); err != nil {
			return nil, err
		}
		b.mapped = *mapped
	}
	return b, nil
}

// allocate allocates the buffer's memory and binds it.
func (b *Buffer) allocate(where Location) error {
	// Ask what memory the buffer needs, and pick its type.
	type requirements struct {
		size, alignment uint64
		types           uint32
	}
	d, needs := b.device, new(requirements)
	call(d.vk.bufferMemoryRequirements, d.device, b.buffer, needs)
	index, err := d.memoryIndex(needs.types, where)
	if err != nil {
		return err
	}

	// Allocate it.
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
	info := &allocateInfo{kind: typeMemoryAllocateInfo, next: unsafe.Pointer(flags), size: needs.size, kindIndex: index}
	handle := new(uint64)
	if err := check("vkAllocateMemory", d.vk.allocateMemory, d.device, info, 0, handle); err != nil {
		return errors.Wrapf(err, "allocate %d MB", b.Size>>20)
	}
	b.memory = *handle
	return check("vkBindBufferMemory", d.vk.bindBufferMemory, d.device, b.buffer, b.memory, 0)
}

// memoryIndex returns the first of the memory types allowed, a bit for each,
// with every flag a location calls for, or without the cached one a driver may
// lack.
func (d *Device) memoryIndex(allowed uint32, where Location) (uint32, error) {
	wanted := map[Location]uint32{
		OnDevice: memoryDeviceLocal,
		Upload:   memoryHostVisible | memoryHostCoherent,
		Readback: memoryHostVisible | memoryHostCoherent | memoryHostCached,
	}[where]
	for _, flags := range []uint32{wanted, wanted &^ memoryHostCached} {
		for i, kind := range d.memory {
			if allowed>>i&1 != 0 && kind.flags&flags == flags {
				return uint32(i), nil
			}
		}
	}
	return 0, errors.New("no memory type fits a buffer")
}

// Free releases the buffer.
func (b *Buffer) Free() {
	if b == nil || b.buffer == 0 {
		return
	}
	call(b.device.vk.destroyBuffer, b.device.device, b.buffer, 0)
	call(b.device.vk.freeMemory, b.device.device, b.memory, 0)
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
	return b, d.copy(b, staging, size)
}

// Receive returns a buffer's contents as a slice of T.
func Receive[T any](d *Device, b *Buffer) ([]T, error) {
	// Copy the buffer to memory the program can read, then out of it.
	staging, err := d.Buffer(b.Size, Readback)
	if err != nil {
		return nil, err
	}
	defer staging.Free()
	if err := d.copy(staging, b, b.Size); err != nil {
		return nil, err
	}
	return append([]T(nil), View[T](staging)...), nil
}

// copy copies size bytes between buffers and waits for it.
func (d *Device) copy(to, from *Buffer, size int) error {
	if size == 0 {
		return nil
	}
	region := &[3]uint64{0, 0, uint64(size)}
	return d.run(func(command uintptr) {
		call(d.vk.copyBuffer, command, from.buffer, to.buffer, 1, region)
	})
}
