package physics

import "github.com/paralin/modlock/source2/kv3"

// Attribute is a collision attribute: the collision group a shape belongs to
// and the interaction layers it is, collides with, and ignores, as the game
// names them, such as "solid", "blocklos" or "Citadel_Bullet".
type Attribute struct {
	// Group is the collision group.
	Group string
	// InteractAs are the layers a shape is.
	InteractAs []string
	// InteractWith are the layers it collides with.
	InteractWith []string
	// Exclude are the layers it ignores.
	Exclude []string
}

// Attributes returns the collision attributes shapes refer to.
func (p *Physics) Attributes() []Attribute {
	var out []Attribute
	for _, item := range kv3.List(p.data["m_collisionAttributes"]) {
		attr, _ := item.(map[string]any)
		group, _ := attr["m_CollisionGroupString"].(string)
		out = append(out, Attribute{
			Group:        group,
			InteractAs:   texts(attr["m_InteractAsStrings"]),
			InteractWith: texts(attr["m_InteractWithStrings"]),
			Exclude:      texts(attr["m_InteractExcludeStrings"]),
		})
	}
	return out
}

// attribute returns a shape's collision attribute index, or -1.
func attribute(item any) int {
	object, _ := item.(map[string]any)
	if value, ok := object["m_nCollisionAttributeIndex"]; ok {
		return int(kv3.Number(value))
	}
	return -1
}

// texts returns a decoded KeyValues3 list of strings.
func texts(value any) []string {
	var out []string
	for _, item := range kv3.List(value) {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
