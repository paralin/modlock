package physics

import "github.com/paralin/modlock/source2/kv3"

// Attribute is a collision attribute: the collision group a shape belongs to
// and its interaction layers, as the game names them, such as "solid",
// "blocklos" or "Citadel_Bullet".
type Attribute struct {
	// Group is the collision group the shape belongs to.
	Group string
	// InteractAs are the layers the shape is.
	InteractAs []string
	// InteractWith are the layers the shape collides with.
	InteractWith []string
	// Exclude are the layers the shape ignores.
	Exclude []string
}

// readAttribute reads a stored collision attribute.
func readAttribute(value any) Attribute {
	stored, _ := value.(map[string]any)
	group, _ := stored["m_CollisionGroupString"].(string)
	return Attribute{
		Group:        group,
		InteractAs:   texts(stored["m_InteractAsStrings"]),
		InteractWith: texts(stored["m_InteractWithStrings"]),
		Exclude:      texts(stored["m_InteractExcludeStrings"]),
	}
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
