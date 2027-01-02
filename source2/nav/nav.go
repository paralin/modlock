// Package nav parses Source 2 version 36 navigation meshes (.nav) and extracts
// triangulated walkable floor geometry per navigation hull.
package nav

import (
	"encoding/binary"
	"math"

	"github.com/pkg/errors"
)

const (
	// Magic is the little-endian file magic of a Source 2 .nav file.
	Magic uint32 = 0xFEEDFACE
	// SupportedVersion is the .nav binary format version parsed by this package.
	SupportedVersion uint32 = 36
	// PlayerWalkableHull is the hull ID for standard player-walkable floor geometry.
	PlayerWalkableHull uint8 = 0
)

// Vec3 is a 3D point or vector in Source 2 world units.
type Vec3 struct {
	// X is the world X coordinate.
	X float32
	// Y is the world Y coordinate.
	Y float32
	// Z is the world Z coordinate.
	Z float32
}

// Triangle is one triangulated floor face in Source 2 world units.
type Triangle struct {
	// A is the first vertex (fan origin).
	A Vec3
	// B is the second vertex.
	B Vec3
	// C is the third vertex.
	C Vec3
}

// Polygon is a convex navigation polygon referencing vertex corners.
type Polygon struct {
	// Corners holds vertex indices into Mesh.Corners.
	Corners []uint32
}

// Area is one navigation area bound to a hull and polygon.
type Area struct {
	// HullID identifies the navigation hull (0 is player-walkable).
	HullID uint8
	// PolygonIndex indexes Mesh.Polygons.
	PolygonIndex uint32
	// HidingSpotCount records the number of hiding spots stored on the area.
	HidingSpotCount uint8
}

// Mesh is a parsed version 36 Source 2 navigation mesh.
type Mesh struct {
	// Version is the parsed format version (36).
	Version uint32
	// Places lists the named place strings in the nav mesh.
	Places []string
	// Corners holds the world-space polygon vertices.
	Corners []Vec3
	// Polygons holds the convex polygons indexing Corners.
	Polygons []Polygon
	// GravityFlags is the raw gravity section flags word.
	GravityFlags uint32
	// GravityVectors holds the optional per-region gravity vectors when (GravityFlags & 1) != 0.
	GravityVectors []Vec3
	// Movables lists the NUL-terminated names of movable nav entries.
	Movables []string
	// Areas holds all parsed navigation areas across every hull.
	Areas []Area
}

// Parse decodes a little-endian Source 2 version 36 .nav binary payload.
func Parse(data []byte) (*Mesh, error) {
	// Validate the 13-byte header: magic (u32), version (u32), 5 unknown bytes.
	if len(data) < 13 {
		return nil, errors.New("nav: truncated header")
	}
	magic := binary.LittleEndian.Uint32(data[0:4])
	if magic != Magic {
		return nil, errors.Errorf("nav: invalid magic 0x%08x", magic)
	}
	version := binary.LittleEndian.Uint32(data[4:8])
	if version != SupportedVersion {
		return nil, errors.Errorf("nav: unsupported version %d (want %d)", version, SupportedVersion)
	}
	pos := 13
	m := &Mesh{Version: version}

	// Read Places: u16 count, each (u16 name_len, bytes), followed by 1 unknown byte.
	if pos+2 > len(data) {
		return nil, errors.New("nav: truncated places count")
	}
	placeCount := int(binary.LittleEndian.Uint16(data[pos : pos+2]))
	pos += 2
	if placeCount > 0 {
		m.Places = make([]string, 0, placeCount)
	}
	for range placeCount {
		if pos+2 > len(data) {
			return nil, errors.New("nav: truncated place length")
		}
		nameLen := int(binary.LittleEndian.Uint16(data[pos : pos+2]))
		pos += 2
		if pos+nameLen > len(data) {
			return nil, errors.New("nav: truncated place name")
		}
		m.Places = append(m.Places, string(data[pos:pos+nameLen]))
		pos += nameLen
	}
	if pos+1 > len(data) {
		return nil, errors.New("nav: truncated post-places byte")
	}
	pos++

	// Skip the first 8-byte-aligned embedded KV3 block.
	var err error
	pos, err = skipAlignedKV3(data, pos)
	if err != nil {
		return nil, errors.Wrap(err, "nav: first embedded kv3")
	}

	// Read Corners: u32 count followed by count * 12 bytes of f32 (x, y, z).
	if pos+4 > len(data) {
		return nil, errors.New("nav: truncated corners count")
	}
	cornerCount := int(binary.LittleEndian.Uint32(data[pos : pos+4]))
	pos += 4
	if cornerCount < 0 || pos+cornerCount*12 > len(data) {
		return nil, errors.New("nav: truncated corners data")
	}
	m.Corners = make([]Vec3, cornerCount)
	for i := range cornerCount {
		m.Corners[i] = Vec3{
			X: math.Float32frombits(binary.LittleEndian.Uint32(data[pos : pos+4])),
			Y: math.Float32frombits(binary.LittleEndian.Uint32(data[pos+4 : pos+8])),
			Z: math.Float32frombits(binary.LittleEndian.Uint32(data[pos+8 : pos+12])),
		}
		pos += 12
	}

	// Read Polygons: u32 count, each [u8 sides, u32[sides], 4 trailing bytes].
	if pos+4 > len(data) {
		return nil, errors.New("nav: truncated polygons count")
	}
	polyCount := int(binary.LittleEndian.Uint32(data[pos : pos+4]))
	pos += 4
	if polyCount < 0 || polyCount > len(data) {
		return nil, errors.New("nav: invalid polygons count")
	}
	m.Polygons = make([]Polygon, polyCount)
	for i := range polyCount {
		if pos+1 > len(data) {
			return nil, errors.New("nav: truncated polygon side count")
		}
		sides := int(data[pos])
		pos++
		if pos+sides*4+4 > len(data) {
			return nil, errors.New("nav: truncated polygon corners")
		}
		corners := make([]uint32, sides)
		for s := range sides {
			c := binary.LittleEndian.Uint32(data[pos : pos+4])
			if int(c) >= cornerCount {
				return nil, errors.Errorf("nav: polygon %d corner index %d out of range (%d)", i, c, cornerCount)
			}
			corners[s] = c
			pos += 4
		}
		pos += 4 // 4 trailing bytes
		m.Polygons[i] = Polygon{Corners: corners}
	}

	// Read Gravity: u32 flags; if (flags & 1) != 0, read u32 count + count * 12 bytes.
	if pos+4 > len(data) {
		return nil, errors.New("nav: truncated gravity flags")
	}
	m.GravityFlags = binary.LittleEndian.Uint32(data[pos : pos+4])
	pos += 4
	if m.GravityFlags&1 != 0 {
		if pos+4 > len(data) {
			return nil, errors.New("nav: truncated gravity vector count")
		}
		gravCount := int(binary.LittleEndian.Uint32(data[pos : pos+4]))
		pos += 4
		if gravCount < 0 || pos+gravCount*12 > len(data) {
			return nil, errors.New("nav: truncated gravity vectors")
		}
		m.GravityVectors = make([]Vec3, gravCount)
		for i := range gravCount {
			m.GravityVectors[i] = Vec3{
				X: math.Float32frombits(binary.LittleEndian.Uint32(data[pos : pos+4])),
				Y: math.Float32frombits(binary.LittleEndian.Uint32(data[pos+4 : pos+8])),
				Z: math.Float32frombits(binary.LittleEndian.Uint32(data[pos+8 : pos+12])),
			}
			pos += 12
		}
	}

	// Read Movables: u32 count, each NUL-terminated string + 48 bytes.
	if pos+4 > len(data) {
		return nil, errors.New("nav: truncated movables count")
	}
	movableCount := int(binary.LittleEndian.Uint32(data[pos : pos+4]))
	pos += 4
	if movableCount > 0 {
		m.Movables = make([]string, 0, movableCount)
	}
	for range movableCount {
		nul := pos
		for nul < len(data) && data[nul] != 0 {
			nul++
		}
		if nul >= len(data) || nul+1+48 > len(data) {
			return nil, errors.New("nav: truncated movable entry")
		}
		m.Movables = append(m.Movables, string(data[pos:nul]))
		pos = nul + 1 + 48
	}

	// Skip the second 8-byte-aligned embedded KV3 block.
	pos, err = skipAlignedKV3(data, pos)
	if err != nil {
		return nil, errors.Wrap(err, "nav: second embedded kv3")
	}

	// Read Areas: u32 count, each with 21-byte header, connection lists, hiding spots, u32, and two ladder lists.
	if pos+4 > len(data) {
		return nil, errors.New("nav: truncated areas count")
	}
	areaCount := int(binary.LittleEndian.Uint32(data[pos : pos+4]))
	pos += 4
	if areaCount < 0 || areaCount > len(data) {
		return nil, errors.New("nav: invalid areas count")
	}
	m.Areas = make([]Area, areaCount)
	for i := range areaCount {
		if pos+21 > len(data) {
			return nil, errors.New("nav: truncated area header")
		}
		hullID := data[pos+12]
		polyIdx := binary.LittleEndian.Uint32(data[pos+13 : pos+17])
		if int(polyIdx) >= polyCount {
			return nil, errors.Errorf("nav: area %d polygon index %d out of range (%d)", i, polyIdx, polyCount)
		}
		pos += 21

		sides := len(m.Polygons[polyIdx].Corners)
		for range sides {
			if pos+4 > len(data) {
				return nil, errors.New("nav: truncated area connection count")
			}
			connCount := int(binary.LittleEndian.Uint32(data[pos : pos+4]))
			pos += 4
			if connCount < 0 || pos+connCount*8 > len(data) {
				return nil, errors.New("nav: truncated area connections")
			}
			pos += connCount * 8
		}

		if pos+1 > len(data) {
			return nil, errors.New("nav: truncated hiding spot count")
		}
		hidingCount := data[pos]
		pos++
		if pos+int(hidingCount)*17+4 > len(data) {
			return nil, errors.New("nav: truncated hiding spots")
		}
		pos += int(hidingCount)*17 + 4 // hiding spots + trailing u32

		for range 2 {
			if pos+4 > len(data) {
				return nil, errors.New("nav: truncated ladder list count")
			}
			ladderCount := int(binary.LittleEndian.Uint32(data[pos : pos+4]))
			pos += 4
			if ladderCount < 0 || pos+ladderCount*4 > len(data) {
				return nil, errors.New("nav: truncated ladder list")
			}
			pos += ladderCount * 4
		}

		m.Areas[i] = Area{
			HullID:          hullID,
			PolygonIndex:    polyIdx,
			HidingSpotCount: hidingCount,
		}
	}
	return m, nil
}

// WalkableTriangles returns the fan-triangulated floor mesh for player
// walkable hull 0.
func (m *Mesh) WalkableTriangles() []Triangle {
	return m.HullTriangles(PlayerWalkableHull)
}

// HullTriangles returns the fan-triangulated floor mesh for the requested
// navigation hull ID.
func (m *Mesh) HullTriangles(hull uint8) []Triangle {
	if m == nil {
		return nil
	}
	var tris []Triangle
	for _, area := range m.Areas {
		if area.HullID != hull || int(area.PolygonIndex) >= len(m.Polygons) {
			continue
		}
		corners := m.Polygons[area.PolygonIndex].Corners
		if len(corners) < 3 {
			continue
		}
		v0 := m.Corners[corners[0]]
		for i := 1; i+1 < len(corners); i++ {
			tris = append(tris, Triangle{
				A: v0,
				B: m.Corners[corners[i]],
				C: m.Corners[corners[i+1]],
			})
		}
	}
	return tris
}

// skipAlignedKV3 aligns pos to an 8-byte boundary and advances past one binary
// KeyValues3 (v1-v5) block.
func skipAlignedKV3(data []byte, pos int) (int, error) {
	pos = (pos + 7) / 8 * 8
	if pos+4 > len(data) {
		return 0, errors.New("truncated kv3 magic")
	}
	magic := binary.LittleEndian.Uint32(data[pos : pos+4])
	ver := magic & 0xff
	if magic>>8 != 0x4b5633 || ver < 1 || ver > 5 {
		return 0, errors.Errorf("invalid kv3 magic 0x%08x at offset %d", magic, pos)
	}
	var size int
	switch ver {
	case 1:
		if pos+40 > len(data) {
			return 0, errors.New("truncated kv3 v1 header")
		}
		comp := binary.LittleEndian.Uint32(data[pos+20 : pos+24])
		uncomp := int(binary.LittleEndian.Uint32(data[pos+24 : pos+28]))
		if comp != 0 {
			uncomp = int(binary.LittleEndian.Uint32(data[pos+28 : pos+32]))
		}
		size = 40 + uncomp
	case 2, 3, 4:
		hdrLen := 64
		if ver == 4 {
			hdrLen = 72
		}
		if pos+hdrLen > len(data) {
			return 0, errors.New("truncated kv3 v2-v4 header")
		}
		comp := binary.LittleEndian.Uint32(data[pos+20 : pos+24])
		packed := int(binary.LittleEndian.Uint32(data[pos+48 : pos+52]))
		if comp != 0 {
			packed = int(binary.LittleEndian.Uint32(data[pos+52 : pos+56]))
		}
		blobs := int(binary.LittleEndian.Uint32(data[pos+56 : pos+60]))
		blobSize := int(binary.LittleEndian.Uint32(data[pos+60 : pos+64]))
		size = hdrLen + packed
		if blobs > 0 && comp == 0 {
			size += blobSize
		}
	case 5:
		if pos+120 > len(data) {
			return 0, errors.New("truncated kv3 v5 header")
		}
		comp := binary.LittleEndian.Uint32(data[pos+20 : pos+24])
		first := int(binary.LittleEndian.Uint32(data[pos+72 : pos+76]))
		second := int(binary.LittleEndian.Uint32(data[pos+80 : pos+84]))
		if comp != 0 {
			first = int(binary.LittleEndian.Uint32(data[pos+76 : pos+80]))
			second = int(binary.LittleEndian.Uint32(data[pos+84 : pos+88]))
		}
		blobs := int(binary.LittleEndian.Uint32(data[pos+56 : pos+60]))
		blobSize := int(binary.LittleEndian.Uint32(data[pos+60 : pos+64]))
		size = 120 + first + second
		if blobs > 0 && comp == 0 {
			size += blobSize
		}
	}
	if size < 0 || pos+size > len(data) {
		return 0, errors.New("kv3 block runs past end of nav")
	}
	return pos + size, nil
}
