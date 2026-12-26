package wasm

// AddonName returns the name of the content addon the mod ships, which {addon}
// expands to: the one its build recorded, or its slug and version for a mod
// built without one.
func (m *Manifest) AddonName() string {
	if addon := m.GetContentAddon(); addon != "" {
		return addon
	}
	return m.GetSlug() + "-" + m.GetVersion()
}
