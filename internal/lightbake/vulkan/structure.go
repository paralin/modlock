package vulkan

import "unsafe"

// Scene is a set of triangles rays can be traced against.
type Scene struct {
	// Address is the acceleration structure's address, which a shader turns
	// into one with accelerationStructureEXT.
	Address uint64

	storage []*Buffer
}

// geometry is VkAccelerationStructureGeometryKHR, whose union is as large as
// its triangles member.
type geometry struct {
	kind         uint32
	next         unsafe.Pointer
	geometryKind uint32
	data         [8]uint64
	flags        uint32
}

// buildInfo is VkAccelerationStructureBuildGeometryInfoKHR.
type buildInfo struct {
	kind          uint32
	next          unsafe.Pointer
	level         uint32
	flags         uint32
	mode          uint32
	source        uint64
	target        uint64
	geometryCount uint32
	geometries    *geometry
	pointers      unsafe.Pointer
	scratch       uint64
}

// Scene builds an acceleration structure over triangles, nine floats each in
// the buffer. A ray's hit names a triangle by its position in the buffer.
func (d *Device) Scene(triangles *Buffer, count int) (*Scene, error) {
	// Build the triangles' structure.
	s := &Scene{}
	mesh := &geometry{kind: typeGeometry, geometryKind: geometryTriangles}
	mesh.data = [8]uint64{
		typeTrianglesData, 0,
		formatR32G32B32, triangles.Address,
		12, uint64(count*3-1) | indexNone<<32,
		0, 0,
	}
	bottom, err := d.build(s, 1, mesh, count)
	if err != nil {
		return nil, err
	}

	// Place it once, untransformed, in the structure rays enter.
	type instance struct {
		transform      [12]float32
		indexAndMask   uint32
		offsetAndFlags uint32
		reference      uint64
	}
	placed, err := Send(d, []instance{{
		transform:      [12]float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0},
		indexAndMask:   0xff << 24,
		offsetAndFlags: instanceNoCull << 24,
		reference:      bottom,
	}})
	if err != nil {
		return nil, err
	}
	s.storage = append(s.storage, placed)
	instances := &geometry{kind: typeGeometry, geometryKind: geometryInstances}
	instances.data = [8]uint64{typeInstancesData, 0, 0, placed.Address}
	s.Address, err = d.build(s, 0, instances, 1)
	return s, err
}

// build builds one acceleration structure of the level given over one
// geometry and returns its address.
func (d *Device) build(s *Scene, level uint32, shape *geometry, primitives int) (uint64, error) {
	// Ask how large it and its scratch memory are.
	info := &buildInfo{kind: typeBuildGeometry, level: level, flags: buildPreferFastTrace, geometryCount: 1, geometries: shape}
	type buildSizes struct {
		kind                       uint32
		next                       unsafe.Pointer
		structure, update, scratch uint64
	}
	sizes := &buildSizes{kind: typeBuildSizes}
	count := new(uint32)
	*count = uint32(primitives)
	call(d.vk.structureSizes, d.device, 1, info, count, sizes)

	// Allocate both.
	storage, err := d.buffer(int(sizes.structure), OnDevice, usageStructure|usageAddress)
	if err != nil {
		return 0, err
	}
	s.storage = append(s.storage, storage)
	const alignment = 256
	scratch, err := d.Buffer(int(sizes.scratch)+alignment, OnDevice)
	if err != nil {
		return 0, err
	}
	defer scratch.Free()

	// Build it on the GPU.
	if info.target, err = d.structure(level, storage, sizes.structure); err != nil {
		return 0, err
	}
	info.scratch = (scratch.Address + alignment - 1) &^ (alignment - 1)
	span := &[4]uint32{uint32(primitives)}
	spans := &[1]*[4]uint32{span}
	if err := d.run(func(command uintptr) {
		call(d.vk.buildStructures, command, 1, info, spans)
	}); err != nil {
		return 0, err
	}

	// Ask for the address shaders reach it by.
	type addressInfo struct {
		kind      uint32
		next      unsafe.Pointer
		structure uint64
	}
	address := &addressInfo{kind: typeStructureDeviceAddress, structure: info.target}
	return uint64(call(d.vk.structureAddress, d.device, address)), nil
}

// structure creates an empty acceleration structure in its storage and
// returns its handle.
func (d *Device) structure(level uint32, storage *Buffer, size uint64) (uint64, error) {
	// Describe where it goes and how large it is.
	type createInfo struct {
		kind    uint32
		next    unsafe.Pointer
		flags   uint32
		buffer  uint64
		offset  uint64
		size    uint64
		level   uint32
		address uint64
	}
	create := &createInfo{kind: typeStructureCreate, buffer: storage.buffer, size: size, level: level}

	// Create it.
	handle := new(uint64)
	err := check("vkCreateAccelerationStructureKHR", d.vk.createStructure, d.device, create, 0, handle)
	return *handle, err
}

// Free releases the scene's memory.
func (s *Scene) Free() {
	for _, buffer := range s.storage {
		buffer.Free()
	}
	s.storage = nil
}
