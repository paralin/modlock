package mod

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/paralin/modlock/src/wasm"
	playerspb "github.com/paralin/modlock/src/wasm/players"
)

// ask is one hero a Cast asked the game for.
type ask struct {
	// slot is the player's slot.
	slot int32
	// hero is the hero's name or id.
	hero string
	// team is the team asked for.
	team int32
}

// recordAsks returns the heroes and respawns the host is asked for, which it
// takes and does nothing about.
func recordAsks(h *testHost) (heroes *[]ask, respawns *[]int32) {
	heroes, respawns = &[]ask{}, &[]int32{}
	h.methods["SelectHero"] = func(data []byte) (message, error) {
		request := &playerspb.SelectHeroRequest{}
		if err := request.UnmarshalVT(data); err != nil {
			return nil, err
		}
		hero, id := request.GetHeroName(), request.GetHeroId()
		if hero == "" {
			hero = strconv.FormatUint(uint64(id), 10)
		} else if named, ok := HeroNamed(hero); ok {
			id = named.ID
		}
		*heroes = append(*heroes, ask{request.GetPlayer(), hero, request.GetTeam()})
		return &playerspb.HeroResponse{Hero: id}, nil
	}
	h.methods["Respawn"] = func(data []byte) (message, error) {
		request := &playerspb.PlayerRequest{}
		err := request.UnmarshalVT(data)
		*respawns = append(*respawns, request.GetPlayer())
		return nil, err
	}
	return heroes, respawns
}

// names is a Cast whose members are their connections' names, and what it told
// the mode.
func names(options CastOptions[string]) (cast *Cast[string], told *[]string) {
	told = &[]string{}
	options.Join = func(connection *Connection) string {
		*told = append(*told, "join "+connection.GetName())
		return connection.GetName()
	}
	options.Leave = func(member string, _ *Connection) { *told = append(*told, "leave "+member) }
	return NewCast(options), told
}

// TestCastFollowsTheRoster makes a member once a human finished joining and
// ends it with the connection, so a reconnect is a leave and a join.
func TestCastFollowsTheRoster(t *testing.T) {
	// Ada finished joining and Bo has not.
	h := useHost(t)
	cast, told := names(CastOptions[string]{})
	report(&Connection{Player: 0, Name: "Ada", Generation: 1, Ready: true}, &Connection{Player: 1, Name: "Bo", Generation: 2})
	h.pawns[0] = &Pawn{Hero: 6, Team: 2, Health: 100}
	cast.Frame(0)
	if member, ok := cast.Get(PlayerOf(0)); !ok || member != "Ada" || cast.Size() != 1 {
		t.Fatalf("the cast holds %q", cast.Members())
	}
	if _, ok := cast.Get(PlayerOf(1)); ok || cast.Pawn(PlayerOf(1)) != nil {
		t.Fatal("a player still joining is a member")
	}
	if cast.Pawn(PlayerOf(0)).GetHero() != 6 {
		t.Fatalf("the member's pawn is %v", cast.Pawn(PlayerOf(0)))
	}

	// Bo finishes, and someone else takes Ada's slot.
	report(&Connection{Player: 0, Name: "Cy", Generation: 3, Ready: true}, &Connection{Player: 1, Name: "Bo", Generation: 2, Ready: true})
	cast.Frame(1)
	if !slices.Equal(cast.Members(), []string{"Cy", "Bo"}) {
		t.Fatalf("the cast holds %q", cast.Members())
	}

	// Everyone leaves.
	report()
	cast.Frame(2)
	if want := []string{"join Ada", "leave Ada", "join Cy", "join Bo", "leave Cy", "leave Bo"}; !slices.Equal(*told, want) || cast.Size() != 0 {
		t.Fatalf("the mode heard %q, want %q", *told, want)
	}
}

// TestCastBots leaves out, seats or removes a bot as the policy says, and
// removes each once.
func TestCastBots(t *testing.T) {
	h := useHost(t)
	var commands []string
	h.methods["ServerCommand"] = func(data []byte) (message, error) {
		request := &wasm.ServerCommandRequest{}
		err := request.UnmarshalVT(data)
		commands = append(commands, request.GetCommand())
		return nil, err
	}
	for policy, want := range map[BotPolicy]struct {
		members  int
		commands []string
	}{
		BotsSkip: {},
		BotsJoin: {members: 1},
		BotsKick: {commands: []string{`kick "Bot"`, `kick "Bot"`}},
	} {
		// The same bot is listed twice, then another takes its slot.
		commands = nil
		cast, _ := names(CastOptions[string]{Bots: policy})
		for i, generation := range []uint32{1, 1, 2} {
			report(&Connection{Player: 3, Name: "Bot", Generation: generation, Ready: true, Bot: true})
			cast.Frame(float64(i))
		}
		if cast.Size() != want.members || !slices.Equal(commands, want.commands) {
			t.Errorf("policy %d holds %d members and ran %q", policy, cast.Size(), commands)
		}
	}
}

// TestCastSeatsTheWant asks for the hero and team a member wants, at most once
// a second, until the member has both.
func TestCastSeatsTheWant(t *testing.T) {
	// Ask again only a second after the last time.
	h := useHost(t)
	heroes, _ := recordAsks(h)
	cast, _ := names(CastOptions[string]{Want: Want{Hero: "Calico", Team: 3}})
	report(&Connection{Player: 0, Name: "Ada", Generation: 1, Ready: true})
	for _, seconds := range []float64{0, 0.5, 1} {
		cast.Frame(seconds)
	}
	calico := ask{0, "hero_nano", 3}
	if want := []ask{calico, calico}; !slices.Equal(*heroes, want) {
		t.Fatalf("asked for %v, want %v", *heroes, want)
	}

	// The hero on the other team is not enough, and on the right one it is.
	h.pawns[0] = &Pawn{Hero: 16, Team: 2, Health: 100}
	cast.Frame(2)
	h.pawns[0] = &Pawn{Hero: 16, Team: 3, Health: 100}
	cast.Frame(3)
	if len(*heroes) != 3 {
		t.Fatalf("asked for %v, want one more for the team", *heroes)
	}

	// A hero change takes the hero for a moment, which the cast waits out.
	h.pawns[0] = &Pawn{Team: 3}
	cast.Frame(10)
	cast.Frame(12.9)
	if len(*heroes) != 3 {
		t.Fatalf("asked for %v while the hero was changing", *heroes)
	}
	cast.Frame(13)
	if len(*heroes) != 4 {
		t.Fatalf("asked for %v, want one more after the change took too long", *heroes)
	}
}

// TestCastPicksASide keeps a member's own hero and team for AnyHero, and puts
// one without a hero on the side with fewer.
func TestCastPicksASide(t *testing.T) {
	h := useHost(t)
	heroes, _ := recordAsks(h)
	cast, _ := names(CastOptions[string]{Want: Want{Hero: AnyHero}})
	report(&Connection{Player: 0, Name: "Ada", Generation: 1, Ready: true}, &Connection{Player: 1, Name: "Bo", Generation: 2, Ready: true})
	h.pawns[0] = &Pawn{Hero: 6, Team: 2, Health: 100}
	cast.Frame(0)
	if len(*heroes) != 1 || (*heroes)[0].slot != 1 || (*heroes)[0].team != 3 {
		t.Fatalf("asked for %v, want a hero for Bo on team 3", *heroes)
	}
	if _, ok := HeroNamed((*heroes)[0].hero); !ok {
		t.Fatalf("asked for %q, which is no released hero", (*heroes)[0].hero)
	}
}

// TestCastReplacesARefusedHero picks another hero for AnyHero once the game
// refuses to move the member's own hero to the team they want.
func TestCastReplacesARefusedHero(t *testing.T) {
	h := useHost(t)
	heroes, _ := recordAsks(h)
	take := h.methods["SelectHero"]
	h.methods["SelectHero"] = func(data []byte) (message, error) {
		response, err := take(data)
		if err == nil && (*heroes)[len(*heroes)-1].hero == "6" {
			return nil, errors.New("the game refused that hero")
		}
		return response, err
	}
	cast, _ := names(CastOptions[string]{Want: Want{Hero: AnyHero, Team: 3}})
	report(&Connection{Player: 0, Name: "Ada", Generation: 1, Ready: true})
	h.pawns[0] = &Pawn{Hero: 6, Team: 2, Health: 100}
	cast.Frame(0)
	cast.Frame(1)
	if len(*heroes) != 2 || (*heroes)[0] != (ask{0, "6", 3}) || (*heroes)[1].team != 3 {
		t.Fatalf("asked for %v, want hero 6 and then another on team 3", *heroes)
	}
	if _, ok := HeroNamed((*heroes)[1].hero); !ok {
		t.Fatalf("asked for %q after the refusal, which is no released hero", (*heroes)[1].hero)
	}
}

// TestCastRespawns brings a fallen hero back once its wait is over.
func TestCastRespawns(t *testing.T) {
	h := useHost(t)
	heroes, respawns := recordAsks(h)
	cast, _ := names(CastOptions[string]{Want: Want{Respawn: 5 * time.Second}})
	report(&Connection{Player: 0, Name: "Ada", Generation: 1, Ready: true})
	h.pawns[0] = &Pawn{Hero: 6, Team: 2, Health: 100}
	cast.Frame(0)
	h.pawns[0] = &Pawn{Hero: 6, Team: 2}
	cast.Frame(10)
	cast.Frame(14.9)
	if len(*respawns) != 0 {
		t.Fatal("a fallen hero came back early")
	}
	cast.Frame(15)
	if !slices.Equal(*respawns, []int32{0}) || len(*heroes) != 0 {
		t.Fatalf("asked for the respawns %v and heroes %v", *respawns, *heroes)
	}
}

// TestCastSeatsTheStranded gives a hero to a human the game left on a team
// without one, but not to a bot, a spectator or a player who is away.
func TestCastSeatsTheStranded(t *testing.T) {
	// Leave four members without a hero, only one of them stranded.
	h := useHost(t)
	heroes, _ := recordAsks(h)
	cast, _ := names(CastOptions[string]{Bots: BotsJoin})
	report(
		&Connection{Player: 0, Name: "Ada", Generation: 1, Ready: true},
		&Connection{Player: 1, Name: "Bot", Generation: 2, Ready: true, Bot: true},
		&Connection{Player: 2, Name: "Cy", Generation: 3, Ready: true},
		&Connection{Player: 3, Name: "Di", Generation: 4, Ready: true, Away: true},
	)
	h.pawns[0], h.pawns[1], h.pawns[2], h.pawns[3] = &Pawn{Team: 3}, &Pawn{Team: 3}, &Pawn{Team: 1}, &Pawn{Team: 3}

	// Give each time to choose, then seat the stranded one.
	cast.Frame(0)
	cast.Frame(2.9)
	if len(*heroes) != 0 {
		t.Fatalf("asked for %v while the players were choosing", *heroes)
	}
	cast.Frame(3)
	if len(*heroes) != 1 || (*heroes)[0].slot != 0 {
		t.Fatalf("asked for %v, want one hero for Ada", *heroes)
	}
}

// TestCastLeavesAFreeHero leaves a human without a hero alone when the want is
// a free hero, and so does the respawn delay, which only brings heroes back.
func TestCastLeavesAFreeHero(t *testing.T) {
	// Leave Ada on a team without a hero.
	h := useHost(t)
	heroes, respawns := recordAsks(h)
	cast, _ := names(CastOptions[string]{Want: Want{Hero: FreeHero}})
	delays := &seats{wishes: map[int32]*wish{}}
	delays.delay(3 * time.Second)
	report(&Connection{Player: 0, Name: "Ada", Generation: 1, Ready: true})
	h.pawns[0] = &Pawn{Team: 2}
	for _, seconds := range []float64{0, 3, 60} {
		cast.Frame(seconds)
		delays.frame(seconds)
	}
	if len(*heroes) != 0 {
		t.Fatalf("asked for %v, want no hero", *heroes)
	}

	// Let the hero she picks fall, and wait for the delay.
	for _, step := range []struct {
		seconds float64
		health  int32
	}{{61, 100}, {62, 0}, {65, 0}} {
		h.pawns[0] = &Pawn{Hero: 6, Team: 2, Health: step.health}
		delays.frame(step.seconds)
	}
	if !slices.Equal(*respawns, []int32{0}) || len(*heroes) != 0 {
		t.Fatalf("asked for the respawns %v and heroes %v", *respawns, *heroes)
	}
}

// TestHeroOf takes a hero by name or by any integer id, and nothing else.
func TestHeroOf(t *testing.T) {
	for _, test := range []struct{ hero, want any }{
		{"haze", "haze"}, {uint32(13), uint32(13)}, {13, uint32(13)}, {int32(13), uint32(13)}, {nil, nil}, {1.5, nil},
	} {
		if got := heroOf(test.hero); got != test.want {
			t.Errorf("heroOf(%v) = %v, want %v", test.hero, got, test.want)
		}
	}
}
