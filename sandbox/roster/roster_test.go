package roster

import (
	"testing"

	"github.com/paralin/modlock/sandbox/hostcall"
	"github.com/paralin/modlock/src/geometry"
	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/players"
)

// mod is the slug of the mod that makes most of the tests' calls.
const mod = "hud"

// human is the player every test seats in slot 0.
var human = &players.Connection{SteamId: 76561197960265728, Name: "Player", Ready: true, Generation: 1}

// TestAddBot seats bots in the slots after the human's, where Players and Pawn
// show the options they were given.
func TestAddBot(t *testing.T) {
	r := New(human)

	// Add two bots; they take slots 1 and 2 and keep the options they were
	// given. The human stays in slot 0.
	first := mustAddBot(t, r, mod, &players.BotOptions{
		Name:     "Abrams",
		Team:     3,
		Hero:     &players.BotOptions_HeroId{HeroId: 4},
		Position: &geometry.Vec3{X: 1, Y: 2, Z: 3},
	})
	if first != 1 {
		t.Fatalf("first bot slot = %d, want 1", first)
	}
	second := mustAddBot(t, r, mod, &players.BotOptions{
		Name: "",
		Team: 2,
		Hero: &players.BotOptions_HeroId{HeroId: 7},
	})
	if second != 2 {
		t.Fatalf("second bot slot = %d, want 2", second)
	}

	// Players lists them after the human, and names one that has no name.
	conns := mustPlayers(t, r, mod)
	if len(conns) != 3 {
		t.Fatalf("Players listed %d, want 3", len(conns))
	}
	if conns[0].GetPlayer() != 0 || conns[0].GetBot() || conns[0].GetSteamId() == 0 {
		t.Fatalf("slot 0 = %+v, want the stand-in human", conns[0])
	}
	if conns[1].GetPlayer() != 1 || !conns[1].GetBot() || conns[1].GetSteamId() != 0 || !conns[1].GetReady() || conns[1].GetName() != "Abrams" || conns[1].GetGeneration() != 1 {
		t.Fatalf("slot 1 = %+v, want a ready bot named Abrams", conns[1])
	}
	if conns[2].GetName() != "Bot 2" {
		t.Fatalf("an unnamed bot was named %q, want Bot 2", conns[2].GetName())
	}

	// Each has a pawn.
	pawn := mustPawn(t, r, mod, 1)
	if pawn.GetHero() != 4 || pawn.GetTeam() != 3 || pawn.GetHealth() <= 0 || pawn.GetEntity() == 0 {
		t.Fatalf("bot pawn = %+v, want hero 4 on team 3", pawn)
	}
	if pawn.GetPosition().GetX() != 1 || pawn.GetPosition().GetY() != 2 || pawn.GetPosition().GetZ() != 3 {
		t.Fatalf("bot position = %+v, want 1,2,3", pawn.GetPosition())
	}
	pawns := mustPawns(t, r, mod)
	if len(pawns) != 3 {
		t.Fatalf("Pawns listed %d, want 3", len(pawns))
	}
}

// TestRemoveBot removes only a bot the calling mod added, and gives its slot
// to the next bot under a new generation.
func TestRemoveBot(t *testing.T) {
	r := New(human)
	mustAddBot(t, r, mod, &players.BotOptions{Name: "Abrams", Team: 3, Hero: &players.BotOptions_HeroId{HeroId: 4}})
	mustAddBot(t, r, mod, &players.BotOptions{Team: 2, Hero: &players.BotOptions_HeroId{HeroId: 7}})

	// RemoveBot only drops a bot this mod added, then a new bot reuses the
	// slot with a new generation.
	if err := callPlayer(r, mod, "RemoveBot", 0).GetError(); err == "" {
		t.Fatal("RemoveBot on the human was accepted")
	}
	if err := callPlayer(r, "other", "RemoveBot", 1).GetError(); err == "" {
		t.Fatal("RemoveBot from another mod was accepted")
	}
	if err := callPlayer(r, mod, "RemoveBot", 1).GetError(); err != "" {
		t.Fatalf("RemoveBot 1: %s", err)
	}
	conns := mustPlayers(t, r, mod)
	if len(conns) != 2 || conns[1].GetPlayer() != 2 {
		t.Fatalf("after RemoveBot, Players = %v", slotsOf(conns))
	}
	reused := mustAddBot(t, r, mod, &players.BotOptions{
		Name: "Viscous",
		Team: 3,
		Hero: &players.BotOptions_HeroId{HeroId: 11},
	})
	if reused != 1 {
		t.Fatalf("reused slot = %d, want 1", reused)
	}
	conns = mustPlayers(t, r, mod)
	if conns[1].GetGeneration() != 2 || conns[1].GetName() != "Viscous" {
		t.Fatalf("reused seat = %+v, want generation 2 named Viscous", conns[1])
	}
}

// TestStandInPawns gives players a hero, a team, a death, a respawn and a
// seat as a spectator, each of which their stored pawn shows without a game.
func TestStandInPawns(t *testing.T) {
	// Only the human selects a hero.
	r := New(human)
	mustAddBot(t, r, mod, &players.BotOptions{Name: "Viscous", Team: 3, Hero: &players.BotOptions_HeroId{HeroId: 11}})
	if err := callSelect(r, mod, 1, 9, 2).GetError(); err == "" {
		t.Fatal("SelectHero on a bot was accepted")
	}
	if err := callSelect(r, mod, 0, 15, 2).GetError(); err != "" {
		t.Fatalf("SelectHero on the human: %s", err)
	}
	if pawn := mustPawn(t, r, mod, 0); pawn.GetHero() != 15 || pawn.GetTeam() != 2 {
		t.Fatalf("human pawn after SelectHero = %+v, want hero 15 team 2", pawn)
	}

	// Move a bot to the other team, kill it and respawn it.
	if err := call(r, mod, "ChangeTeam", &players.ChangeTeamRequest{Player: 1, Team: 2}).GetError(); err != "" {
		t.Fatalf("ChangeTeam on a bot: %s", err)
	}
	if mustPawn(t, r, mod, 1).GetTeam() != 2 {
		t.Fatal("ChangeTeam did not update the bot pawn")
	}
	if err := callPlayer(r, mod, "Kill", 1).GetError(); err != "" {
		t.Fatalf("Kill: %s", err)
	}
	if mustPawn(t, r, mod, 1).GetHealth() != 0 {
		t.Fatal("Kill did not zero the bot's health")
	}
	if err := callPlayer(r, mod, "Respawn", 1).GetError(); err != "" {
		t.Fatalf("Respawn: %s", err)
	}
	revived := mustPawn(t, r, mod, 1)
	if revived.GetHealth() != maxHealth || revived.GetHero() != 11 {
		t.Fatalf("respawned pawn = %+v, want full health and hero 11", revived)
	}

	// A spectator has no pawn until they respawn with the hero they had.
	if err := callPlayer(r, mod, "Spectate", 1).GetError(); err != "" {
		t.Fatalf("Spectate: %s", err)
	}
	if mustPawn(t, r, mod, 1) != nil {
		t.Fatal("Spectate left a pawn")
	}
	if err := callPlayer(r, mod, "Respawn", 1).GetError(); err != "" {
		t.Fatalf("Respawn after spectate: %s", err)
	}
	if mustPawn(t, r, mod, 1) == nil || mustPawn(t, r, mod, 1).GetHero() != 11 {
		t.Fatal("Respawn after spectate did not restore the bot's hero")
	}
}

// TestAddBotRefusesHero refuses a hero's name, which the sandbox cannot
// resolve, and a bot with no hero.
func TestAddBotRefusesHero(t *testing.T) {
	r := New(human)
	if call(r, mod, "AddBot", &players.BotOptions{
		Name: "Named",
		Hero: &players.BotOptions_HeroName{HeroName: "hero_wraith"},
	}).GetError() == "" {
		t.Fatal("AddBot with an unresolvable hero name was accepted")
	}
	if call(r, mod, "AddBot", &players.BotOptions{Name: "Empty"}).GetError() == "" {
		t.Fatal("AddBot without a hero was accepted")
	}
}

// TestTakeBots removes the bots a mod added, as when it stops, and puts them
// back, as when its reload fails.
func TestTakeBots(t *testing.T) {
	r := New(human)
	mustAddBot(t, r, mod, &players.BotOptions{Name: "Abrams", Team: 3, Hero: &players.BotOptions_HeroId{HeroId: 4}})
	mustAddBot(t, r, mod, &players.BotOptions{Team: 2, Hero: &players.BotOptions_HeroId{HeroId: 7}})
	held := r.Take(mod)
	if len(mustPlayers(t, r, mod)) != 1 {
		t.Fatalf("after take, Players listed %d, want only the human", len(mustPlayers(t, r, mod)))
	}
	r.Restore(held)
	if got := slotsOf(mustPlayers(t, r, mod)); len(got) != 3 {
		t.Fatalf("restore listed %v, want the two bots back", got)
	}
	r.Take(mod)
	if len(mustPlayers(t, r, mod)) != 1 {
		t.Fatal("take left bots in the roster")
	}
}

// call makes one of a mod's calls and returns the reply.
func call(r *Roster, mod, method string, request hostcall.Message) *wasm.Reply {
	payload, _ := request.MarshalVT()
	return r.Answer(mod, &wasm.Call{Method: method, Request: payload})
}

// mustAnswer makes one call and decodes its response.
func mustAnswer(t *testing.T, r *Roster, mod, method string, request, response hostcall.Message) {
	t.Helper()
	reply := call(r, mod, method, request)
	if reply.GetError() != "" {
		t.Fatalf("%s: %s", method, reply.GetError())
	}
	if err := response.UnmarshalVT(reply.GetResponse()); err != nil {
		t.Fatal(err)
	}
}

// mustAddBot seats a bot and returns its slot.
func mustAddBot(t *testing.T, r *Roster, mod string, options *players.BotOptions) int32 {
	t.Helper()
	response := &players.BotResponse{}
	mustAnswer(t, r, mod, "AddBot", options, response)
	return response.GetPlayer()
}

// mustPlayers lists the connections.
func mustPlayers(t *testing.T, r *Roster, mod string) []*players.Connection {
	t.Helper()
	response := &players.PlayersResponse{}
	mustAnswer(t, r, mod, "Players", &wasm.Empty{}, response)
	return response.GetPlayers()
}

// mustPawn returns the pawn in slot, or nil for a spectator.
func mustPawn(t *testing.T, r *Roster, mod string, slot int32) *players.Pawn {
	t.Helper()
	response := &players.PawnResponse{}
	mustAnswer(t, r, mod, "Pawn", &players.PlayerRequest{Player: slot}, response)
	return response.GetPawn()
}

// mustPawns lists the pawns.
func mustPawns(t *testing.T, r *Roster, mod string) []*players.PlayerPawn {
	t.Helper()
	response := &players.PawnsResponse{}
	mustAnswer(t, r, mod, "Pawns", &wasm.Empty{}, response)
	return response.GetPawns()
}

// callPlayer makes a call that names only a player.
func callPlayer(r *Roster, mod, method string, slot int32) *wasm.Reply {
	return call(r, mod, method, &players.PlayerRequest{Player: slot})
}

// callSelect gives the player in slot a hero and a team.
func callSelect(r *Roster, mod string, slot int32, hero uint32, team int32) *wasm.Reply {
	return call(r, mod, "SelectHero", &players.SelectHeroRequest{
		Player: slot,
		Hero:   &players.SelectHeroRequest_HeroId{HeroId: hero},
		Team:   team,
	})
}

// slotsOf returns each connection's slot.
func slotsOf(conns []*players.Connection) []int32 {
	slots := make([]int32, len(conns))
	for i, conn := range conns {
		slots[i] = conn.GetPlayer()
	}
	return slots
}
