package mod

import "testing"

// TestItemID hashes names whose lengths leave each remainder of four as the
// game does.
func TestItemID(t *testing.T) {
	for name, want := range map[string]uint32{
		"upgrade_aoe_root":            1152158042,
		"upgrade_ability_refresher":   677738769,
		"upgrade_acolytes_glove":      465043967,
		"upgrade_ability_power_shard": 630839635,
	} {
		if got := ItemID(name); got != want {
			t.Errorf("ItemID(%q) = %d, want %d", name, got, want)
		}
	}
}
