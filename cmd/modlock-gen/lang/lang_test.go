package lang

import "testing"

// TestSpelling checks each way the generator respells names and comments.
func TestSpelling(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{Camel("npc_trooper_boss"), "NpcTrooperBoss"},
		{LowerCamel("MaxHealth"), "maxHealth"},
		{LowerCamel("max_health"), "maxHealth"},
		{Snake("maxHealth"), "max_health"},
		{Article("Ability"), "an Ability"},
		{Python.Name("from"), "from_"},
		{Luau.Key("end"), `["end"]`},
		{Luau.ListOf(Luau.Scalar("fixed64")), "{ number }"},
		{TypeScript.Scalar("uint64"), "bigint"},
		{Sentence(" Is it on? "), "Is it on?"},
		{Sentence("Sets it.."), "Sets it."},
		{Comment("  //", "One.\n\nTwo."), "  // One.\n  //\n  // Two.\n"},
		{JSDoc("", "Short."), "/** Short. */\n"},
		{JSDoc("  ", "One.\nTwo."), "  /**\n   * One.\n   * Two.\n   */\n"},
		{Docstring("    ", "One.\n\nTwo."), "    \"\"\"One.\n\n    Two.\n    \"\"\"\n"},
		{Docstring("", `a "\" b`), `"""a "\\" b"""` + "\n"},
		{Wrap("# ", ""), ""},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
}
