package world

import (
	"math"
	"strconv"
	"strings"

	"github.com/paralin/modlock/source2/entitylump"
	"github.com/paralin/modlock/src/geometry"
	"github.com/paralin/modlock/src/wasm/entities"
	"github.com/paralin/modlock/src/wasm/fields"
)

// fieldValue reads a keyvalue as kind, or returns nil when it does not fit.
func fieldValue(raw any, kind fields.FieldType) *fields.FieldValue {
	switch kind {
	case fields.FieldType_FIELD_TYPE_BOOL:
		if text, ok := raw.(string); ok {
			if flag, err := strconv.ParseBool(strings.TrimSpace(text)); err == nil {
				return &fields.FieldValue{Value: &fields.FieldValue_Boolean{Boolean: flag}}
			}
		}
		return &fields.FieldValue{Value: &fields.FieldValue_Boolean{Boolean: entitylump.Number(raw) != 0}}
	case fields.FieldType_FIELD_TYPE_STRING:
		if text, ok := raw.(string); ok {
			return &fields.FieldValue{Value: &fields.FieldValue_Text{Text: text}}
		}
		return nil
	case fields.FieldType_FIELD_TYPE_VECTOR:
		if vector, ok := vec3Of(raw); ok {
			return &fields.FieldValue{Value: &fields.FieldValue_Vector{Vector: vector}}
		}
		return nil
	case fields.FieldType_FIELD_TYPE_INT64, fields.FieldType_FIELD_TYPE_UINT64:
		return &fields.FieldValue{Value: &fields.FieldValue_Integer{Integer: int64(entitylump.Number(raw))}}
	default:
		return &fields.FieldValue{Value: &fields.FieldValue_Number{Number: entitylump.Number(raw)}}
	}
}

// rawOfField returns a schema field's value as a keyvalue fieldValue can read
// back, or nil when it holds nothing.
func rawOfField(value *fields.FieldValue) any {
	switch v := value.GetValue().(type) {
	case *fields.FieldValue_Boolean:
		return v.Boolean
	case *fields.FieldValue_Number:
		return v.Number
	case *fields.FieldValue_Integer:
		return v.Integer
	case *fields.FieldValue_Text:
		return v.Text
	case *fields.FieldValue_Vector:
		if v.Vector != nil {
			return []any{v.Vector.GetX(), v.Vector.GetY(), v.Vector.GetZ()}
		}
	}
	return nil
}

// rawOfEntity returns a spawn key's value the same way, or nil when the pair
// has no value.
func rawOfEntity(value *entities.EntityValue) any {
	switch v := value.GetValue().(type) {
	case *entities.EntityValue_Boolean:
		return v.Boolean
	case *entities.EntityValue_Integer:
		return int64(v.Integer)
	case *entities.EntityValue_Number:
		return float64(v.Number)
	case *entities.EntityValue_Text:
		return v.Text
	case *entities.EntityValue_Vector:
		if v.Vector != nil {
			return []any{v.Vector.GetX(), v.Vector.GetY(), v.Vector.GetZ()}
		}
	case *entities.EntityValue_Color:
		return int64(v.Color)
	}
	return nil
}

// vec3Of reads a keyvalue as a vector, or reports that it is not one.
func vec3Of(raw any) (*geometry.Vec3, bool) {
	x, y, z, ok := threeNumbers(raw)
	if !ok {
		return nil, false
	}
	return &geometry.Vec3{X: x, Y: y, Z: z}, true
}

// anglesOf reads a keyvalue as pitch, yaw and roll, or reports that it is not
// angles.
func anglesOf(raw any) (*geometry.EulerAngles, bool) {
	pitch, yaw, roll, ok := threeNumbers(raw)
	if !ok {
		return nil, false
	}
	return &geometry.EulerAngles{Pitch: pitch, Yaw: yaw, Roll: roll}, true
}

// threeNumbers reads a keyvalue of three numbers: a decoded array, or text
// such as "0 90 0", as Hammer writes vectors.
func threeNumbers(raw any) (x, y, z float64, ok bool) {
	var parts []any
	switch v := raw.(type) {
	case string:
		for _, field := range strings.Fields(v) {
			parts = append(parts, field)
		}
	case []any:
		parts = v
	}
	if len(parts) < 3 {
		return 0, 0, 0, false
	}
	return entitylump.Number(parts[0]), entitylump.Number(parts[1]), entitylump.Number(parts[2]), true
}

// finiteParts returns the position and facing a move applies: it leaves out
// each part that holds NaN or infinity, and says so once for each call and part.
func (m *modWorld) finiteParts(call string, position *geometry.Vec3, facing *geometry.EulerAngles, velocity *geometry.Vec3) (*geometry.Vec3, *geometry.EulerAngles) {
	if !finitePlacement(position, nil) {
		m.warnDropped(call, "position")
		position = nil
	}
	if !finitePlacement(nil, facing) {
		m.warnDropped(call, "facing")
		facing = nil
	}
	if !finitePlacement(velocity, nil) {
		m.warnDropped(call, "velocity")
	}
	return position, facing
}

// warnDropped tells the mod that call left out a part of a move.
func (m *modWorld) warnDropped(call, part string) {
	line := call + ": left out a " + part + " that is not finite"
	if _, warned := m.warned[line]; warned {
		return
	}
	m.warned[line] = struct{}{}
	m.warn(line)
}

// finitePlacement reports whether the host would place an entity at position
// and facing. The host places entities in float32, so a number past float32's
// range is nonfinite there too.
func finitePlacement(position *geometry.Vec3, facing *geometry.EulerAngles) bool {
	for _, v := range []float64{
		position.GetX(), position.GetY(), position.GetZ(),
		facing.GetPitch(), facing.GetYaw(), facing.GetRoll(),
	} {
		if placed := float64(float32(v)); math.IsNaN(placed) || math.IsInf(placed, 0) {
			return false
		}
	}
	return true
}
