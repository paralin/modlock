package roster

import (
	"github.com/paralin/modlock/sandbox/hostcall"
	"github.com/paralin/modlock/src/geometry"
	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/movement"
	"github.com/paralin/modlock/src/wasm/players"
	"github.com/pkg/errors"
)

// errNoPlayer is how the host refuses an empty slot.
var errNoPlayer = errors.New("no player is in that slot")

// errNonfinite is how the host refuses to move a hero by NaN or infinity.
var errNonfinite = errors.New("a move needs finite numbers")

// caller is the roster as one mod calls it.
type caller struct {
	*Roster
	// slug names the mod, which removes only the bots it added.
	slug string
}

// calls holds what answers each host call on the roster, by method.
var calls = map[string]hostcall.Handler[caller]{
	// List the players and their pawns.
	"Players": hostcall.Handle(caller.listPlayers),
	"Pawn":    hostcall.Handle(caller.readPawn),
	"Pawns":   hostcall.Handle(caller.listPawns),

	// Seat bots, and give a player a hero, a team or neither.
	"AddBot":     hostcall.Handle(caller.addBot),
	"RemoveBot":  hostcall.Handle(caller.removeBot),
	"SelectHero": hostcall.Handle(caller.selectHero),
	"ChangeTeam": hostcall.Handle(caller.changeTeam),
	"Spectate":   hostcall.Handle(caller.spectate),
	"Kill":       hostcall.Handle(caller.kill),
	"Respawn":    hostcall.Handle(caller.respawn),

	// Place a player's pawn and sample where it goes.
	"Teleport":      hostcall.Handle(caller.teleport),
	"MovePlayer":    hostcall.Handle(caller.movePlayer),
	"WatchMovement": hostcall.Handle(caller.watchMovement),
}

// Answer answers a host call from the mod slug, or returns nil for a method
// that is not the roster's.
func (r *Roster) Answer(slug string, call *wasm.Call) *wasm.Reply {
	handle := calls[call.GetMethod()]
	if handle == nil {
		return nil
	}
	return handle(caller{Roster: r, slug: slug}, call)
}

// seat returns the occupied seat in slot, or refuses an empty slot or one past
// the roster.
func (r *Roster) seat(slot int32) (*seat, error) {
	if slot < 0 || slot >= maxSlots || r.seats[slot] == nil {
		return nil, errNoPlayer
	}
	return r.seats[slot], nil
}

// listPlayers answers with every connection.
func (r *Roster) listPlayers(*wasm.Empty) (hostcall.Message, error) {
	return &players.PlayersResponse{Players: r.connections()}, nil
}

// readPawn answers with a slot's stand-in pawn, or none for a spectator or an
// empty slot.
func (r *Roster) readPawn(request *players.PlayerRequest) (hostcall.Message, error) {
	occupied, err := r.seat(request.GetPlayer())
	if err != nil {
		return &players.PawnResponse{}, nil
	}
	return &players.PawnResponse{Pawn: occupied.pawn}, nil
}

// listPawns answers with every stand-in pawn, in slot order.
func (r *Roster) listPawns(*wasm.Empty) (hostcall.Message, error) {
	response := &players.PawnsResponse{}
	for slot, occupied := range r.occupied() {
		if occupied.pawn != nil {
			response.Pawns = append(response.Pawns, &players.PlayerPawn{Player: slot, Pawn: occupied.pawn})
		}
	}
	return response, nil
}

// addBot seats a ready bot with steam ID 0 in the lowest free slot and answers
// with the slot. Players lists it at once; the mods hear it join in the next
// report, as a host call never nests an event.
func (c caller) addBot(options *players.BotOptions) (hostcall.Message, error) {
	// Refuse a hero the sandbox cannot give.
	hero, err := resolveHero(options.GetHeroName(), options.GetHeroId())
	if err != nil {
		return nil, err
	}

	// Seat the bot.
	slot, ok := c.add(&seat{
		conn:     &players.Connection{Name: options.GetName(), Bot: true, Ready: true},
		addedBy:  c.slug,
		hero:     hero,
		team:     options.GetTeam(),
		position: hostcall.Vec3(options.GetPosition()),
	})
	if !ok {
		return nil, errors.New("every player slot is taken")
	}
	return &players.BotResponse{Player: slot}, nil
}

// removeBot removes a bot the mod added. Like the host, it refuses the human
// and a bot another mod added.
func (c caller) removeBot(request *players.PlayerRequest) (hostcall.Message, error) {
	occupied, err := c.seat(request.GetPlayer())
	if err != nil || !occupied.conn.GetBot() || occupied.addedBy != c.slug {
		return nil, errors.New("the mod added no bot in that slot")
	}
	c.remove(request.GetPlayer())
	return nil, nil
}

// selectHero gives the human a hero and a new stand-in pawn. A bot keeps the
// hero AddBot gave it, as on the host.
func (r *Roster) selectHero(request *players.SelectHeroRequest) (hostcall.Message, error) {
	// Find the human and resolve the hero and team.
	occupied, err := r.seat(request.GetPlayer())
	if err != nil {
		return nil, err
	}
	if occupied.conn.GetBot() {
		return nil, errors.New("a bot keeps the hero AddBot gave it")
	}
	hero, err := resolveHero(request.GetHeroName(), request.GetHeroId())
	if err != nil {
		return nil, err
	}

	// Spawn the hero; team 0 keeps the seat's team.
	if team := request.GetTeam(); team != 0 {
		if err := checkTeam(team); err != nil {
			return nil, err
		}
		occupied.team = team
	}
	occupied.hero = hero
	occupied.pawn = r.newPawn(occupied)
	return &players.HeroResponse{Hero: hero}, nil
}

// resolveHero returns the hero a request names by its identifier. The game
// resolves names from its own hero data, which the sandbox does not have.
func resolveHero(name string, id uint32) (uint32, error) {
	if name != "" {
		return 0, errors.New("the sandbox resolves heroes by id only")
	}
	if id == 0 {
		return 0, errors.New("a hero is required")
	}
	return id, nil
}

// checkTeam refuses a team no player can be on.
func checkTeam(team int32) error {
	if team != 2 && team != 3 {
		return errors.New("team is 2 or 3")
	}
	return nil
}

// changeTeam moves a player, and their pawn when they have one, to a team.
func (r *Roster) changeTeam(request *players.ChangeTeamRequest) (hostcall.Message, error) {
	// Find the player and check the team.
	occupied, err := r.seat(request.GetPlayer())
	if err != nil {
		return nil, err
	}
	if err := checkTeam(request.GetTeam()); err != nil {
		return nil, err
	}

	// Change the seat's team, and its pawn's while it has one.
	occupied.team = request.GetTeam()
	if occupied.pawn != nil {
		occupied.pawn.Team = occupied.team
	}
	return nil, nil
}

// spectate drops a player's stand-in pawn, as a spectator has none.
func (r *Roster) spectate(request *players.PlayerRequest) (hostcall.Message, error) {
	occupied, err := r.seat(request.GetPlayer())
	if err != nil {
		return nil, err
	}
	occupied.pawn = nil
	return nil, nil
}

// kill zeroes the stand-in pawn's health, or does nothing while they spectate.
func (r *Roster) kill(request *players.PlayerRequest) (hostcall.Message, error) {
	occupied, err := r.seat(request.GetPlayer())
	if err != nil {
		return nil, err
	}
	if occupied.pawn != nil {
		occupied.pawn.Health = 0
	}
	return nil, nil
}

// respawn gives a player a new stand-in pawn of their hero, or does nothing
// before the human picks one.
func (r *Roster) respawn(request *players.PlayerRequest) (hostcall.Message, error) {
	occupied, err := r.seat(request.GetPlayer())
	if err != nil {
		return nil, err
	}
	if occupied.hero != 0 {
		occupied.pawn = r.newPawn(occupied)
	}
	return nil, nil
}

// teleport places a living pawn at once and turns its aim and camera. Like the
// game's teleport, it keeps the pawn's velocity unless the request sets one.
func (r *Roster) teleport(request *movement.TeleportRequest) (hostcall.Message, error) {
	// Refuse a pose or a motion that is not finite, then find the living pawn.
	if !hostcall.Finite(request.GetPosition(), request.GetFacing()) || !hostcall.Finite(request.GetVelocity(), nil) {
		return nil, errNonfinite
	}
	occupied, err := r.living(request.GetPlayer())
	if err != nil {
		return nil, err
	}

	// Place it, moving as it was unless the request says otherwise.
	velocity := request.GetVelocity()
	if velocity == nil {
		velocity = occupied.pawn.GetVelocity()
	}
	occupied.place(request.GetPosition(), request.GetFacing(), velocity)
	occupied.pawn.CameraAngles = hostcall.Angles(request.GetFacing())
	return nil, nil
}

// movePlayer sets a living pawn's pose for this step at once, with the velocity
// the request gives or none, and leaves the camera alone. A recording
// interpolates by calling it each frame.
func (r *Roster) movePlayer(request *movement.MovePlayerRequest) (hostcall.Message, error) {
	if !hostcall.Finite(request.GetPosition(), request.GetFacing()) || !hostcall.Finite(request.GetVelocity(), nil) {
		return nil, errNonfinite
	}
	occupied, err := r.living(request.GetPlayer())
	if err != nil {
		return nil, err
	}
	occupied.place(request.GetPosition(), request.GetFacing(), request.GetVelocity())
	return nil, nil
}

// living returns the seat in slot while its pawn lives, or the host's reason it
// does not.
func (r *Roster) living(slot int32) (*seat, error) {
	occupied, err := r.seat(slot)
	if err != nil {
		return nil, err
	}
	if occupied.pawn.GetHealth() <= 0 {
		return nil, errors.New("the player has no live hero")
	}
	return occupied, nil
}

// place stands the seat's pawn at position, aimed at facing and moving at
// velocity, and keeps the position for the seat's next pawn.
func (s *seat) place(position *geometry.Vec3, facing *geometry.EulerAngles, velocity *geometry.Vec3) {
	// Keep the position, then pose the pawn there.
	s.position = hostcall.Vec3(position)
	s.pawn.Position = hostcall.Vec3(position)
	s.pawn.EyePosition = eyePosition(position)
	s.pawn.EyeAngles = hostcall.Angles(facing)
	s.pawn.Velocity = hostcall.Vec3(velocity)
}

// watchMovement starts or stops movement samples of a slot, occupied or not.
func (r *Roster) watchMovement(request *movement.WatchMovementRequest) (hostcall.Message, error) {
	slot := request.GetPlayer()
	if slot < 0 || slot >= maxSlots {
		return nil, errors.New("no player has that slot")
	}
	r.watched[slot] = request.GetWatch()
	return nil, nil
}
