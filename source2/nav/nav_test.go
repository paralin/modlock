package nav

import (
	"encoding/binary"
	"math"
	"testing"
)

// appendMinimalKV3v5 appends an 8-byte-aligned empty uncompressed KV3 v5 block.
func appendMinimalKV3v5(buf []byte) []byte {
	for len(buf)%8 != 0 {
		buf = append(buf, 0)
	}
	hdr := make([]byte, 120)
	binary.LittleEndian.PutUint32(hdr[0:4], 0x4b563305)
	return append(buf, hdr...)
}

// TestParseNavV36EdgeCases builds a synthetic version 36 .nav payload with
// non-empty Places, (gravity_flags & 1) != 0 gravity vectors, Movables,
// non-zero hiding spots, and multiple hulls, and verifies hull-0 triangulation.
func TestParseNavV36EdgeCases(t *testing.T) {
	var b []byte
	// Header: magic, version 36, 5 unknown bytes.
	b = binary.LittleEndian.AppendUint32(b, Magic)
	b = binary.LittleEndian.AppendUint32(b, SupportedVersion)
	b = append(b, 1, 2, 3, 4, 5)

	// Places: 2 places + 1 unknown byte.
	b = binary.LittleEndian.AppendUint16(b, 2)
	for _, name := range []string{"MidLane", "Base"} {
		b = binary.LittleEndian.AppendUint16(b, uint16(len(name)))
		b = append(b, name...)
	}
	b = append(b, 0x42)

	// First embedded KV3 block (aligned to 8 bytes).
	b = appendMinimalKV3v5(b)

	// Corners: 5 vertices (quad for hull 0 + triangle for hull 1).
	corners := []Vec3{
		{0, 0, 10},
		{100, 0, 10},
		{100, 100, 10},
		{0, 100, 10},
		{200, 200, 50},
	}
	b = binary.LittleEndian.AppendUint32(b, uint32(len(corners)))
	for _, c := range corners {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(c.X))
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(c.Y))
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(c.Z))
	}

	// Polygons: poly 0 is a 4-sided quad; poly 1 is a 3-sided triangle.
	b = binary.LittleEndian.AppendUint32(b, 2)
	b = append(b, 4)
	for _, idx := range []uint32{0, 1, 2, 3} {
		b = binary.LittleEndian.AppendUint32(b, idx)
	}
	b = binary.LittleEndian.AppendUint32(b, 0)
	b = append(b, 3)
	for _, idx := range []uint32{1, 2, 4} {
		b = binary.LittleEndian.AppendUint32(b, idx)
	}
	b = binary.LittleEndian.AppendUint32(b, 0)

	// Gravity: flags = 1 with 1 gravity vector (0, 0, -1).
	b = binary.LittleEndian.AppendUint32(b, 1)
	b = binary.LittleEndian.AppendUint32(b, 1)
	b = binary.LittleEndian.AppendUint32(b, math.Float32bits(0))
	b = binary.LittleEndian.AppendUint32(b, math.Float32bits(0))
	b = binary.LittleEndian.AppendUint32(b, math.Float32bits(-1))

	// Movables: 1 entry "elevator" + NUL + 48 bytes.
	b = binary.LittleEndian.AppendUint32(b, 1)
	b = append(b, "elevator\x00"...)
	b = append(b, make([]byte, 48)...)

	// Second embedded KV3 block (aligned to 8 bytes).
	b = appendMinimalKV3v5(b)

	// Areas: 2 areas (area 0 on hull 0 with 2 hiding spots, area 1 on hull 1 with 0 hiding spots).
	b = binary.LittleEndian.AppendUint32(b, 2)
	appendArea := func(hull uint8, polyIdx uint32, sides int, hiding uint8) {
		hdr := make([]byte, 21)
		hdr[12] = hull
		binary.LittleEndian.PutUint32(hdr[13:17], polyIdx)
		b = append(b, hdr...)
		for range sides {
			b = binary.LittleEndian.AppendUint32(b, 1)
			b = append(b, make([]byte, 8)...)
		}
		b = append(b, hiding)
		b = append(b, make([]byte, int(hiding)*17)...)
		b = binary.LittleEndian.AppendUint32(b, 0)
		// Two ladder lists (1 entry each).
		b = binary.LittleEndian.AppendUint32(b, 1)
		b = binary.LittleEndian.AppendUint32(b, 99)
		b = binary.LittleEndian.AppendUint32(b, 0)
	}
	appendArea(0, 0, 4, 2)
	appendArea(1, 1, 3, 0)

	mesh, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(mesh.Places) != 2 || mesh.Places[0] != "MidLane" || mesh.Places[1] != "Base" {
		t.Fatalf("places: %+v", mesh.Places)
	}
	if len(mesh.GravityVectors) != 1 || mesh.GravityVectors[0] != (Vec3{0, 0, -1}) {
		t.Fatalf("gravity: %+v", mesh.GravityVectors)
	}
	if len(mesh.Movables) != 1 || mesh.Movables[0] != "elevator" {
		t.Fatalf("movables: %+v", mesh.Movables)
	}
	if len(mesh.Areas) != 2 || mesh.Areas[0].HidingSpotCount != 2 || mesh.Areas[1].HullID != 1 {
		t.Fatalf("areas: %+v", mesh.Areas)
	}

	// Hull 0 quad fan-triangulates into 2 triangles; hull 1 produces 1 triangle.
	walkable := mesh.WalkableTriangles()
	if len(walkable) != 2 {
		t.Fatalf("walkable triangles: got %d, want 2", len(walkable))
	}
	if walkable[0] != (Triangle{corners[0], corners[1], corners[2]}) ||
		walkable[1] != (Triangle{corners[0], corners[2], corners[3]}) {
		t.Fatalf("walkable tris: %+v", walkable)
	}
	if hull1 := mesh.HullTriangles(1); len(hull1) != 1 {
		t.Fatalf("hull 1 triangles: got %d, want 1", len(hull1))
	}
}
