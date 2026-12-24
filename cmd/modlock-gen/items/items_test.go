package items

import (
	"slices"
	"testing"
)

// TestID checks ids the game gives items whose names leave each remainder of
// four bytes.
func TestID(t *testing.T) {
	for name, want := range map[string]uint32{
		"upgrade_aoe_root":            1152158042,
		"upgrade_ability_refresher":   677738769,
		"upgrade_acolytes_glove":      465043967,
		"upgrade_ability_power_shard": 630839635,
	} {
		if got := ID(name); got != want {
			t.Errorf("%s has id %d, want %d", name, got, want)
		}
	}
}

// TestRows checks that only an enabled item with a slot, tier and icon gets a
// row, and that a nested field does not count as the item's own.
func TestRows(t *testing.T) {
	const item = `
		m_eAbilityType = "EAbilityType_Item"
		m_eItemSlotType = "EItemSlotType_Tech"
		m_iItemTier = "EModTier_4"
		m_strAbilityImage = panorama:"file://{images}/echo.psd"
`
	rows := Rows("{\n\tupgrade_b = \n\t{" + item + "\t\tm_eAbilityActivation = \"CITADEL_ABILITY_ACTIVATION_PASSIVE\"\n\t\t\tm_bDisabled = true\n\t}\n" +
		"\tupgrade_off = \n\t{" + item + "\t\tm_bDisabled = true\n\t}\n" +
		"\tcitadel_ability = \n\t{\n\t\tm_eAbilityType = \"EAbilityType_Signature\"\n\t}\n" +
		"\tupgrade_ability_power_shard = \n\t{" + item + "\t\tm_TargetAbilityEffectsToApply = \"IMBUE\"\n\t}\n}\n")
	want := []string{
		"  { name: 'upgrade_ability_power_shard', id: 630839635, slot: 'spirit', tier: 4, active: true, imbue: true, icon: 'file://{images}/echo.psd' },",
		"  { name: 'upgrade_b', id: 1948437013, slot: 'spirit', tier: 4, active: false, imbue: false, icon: 'file://{images}/echo.psd' },",
	}
	if !slices.Equal(rows, want) {
		t.Errorf("got rows %q", rows)
	}
}
