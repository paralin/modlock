# The modlock library writes Modlock mods in Python. A mod registers its
# handlers when its main module runs; modlock-host runs the mod in a sandbox
# inside the game server and calls the handlers on the server's frame
# thread, one at a time.
#
#   import modlock
#
#   @modlock.command("hello")
#   def hello(player: modlock.Player, args: str) -> None:
#       player.chat("Hello from Python!")
#
# Build it with modlock build.
#
# The calls into the game and their types above are generated from the
# schema. A call that fails logs why in the server log and returns False or
# None, so a mod can retry on a later frame instead of stopping. print writes
# to the server log.

import io
import math
import random
import sys
import traceback
from collections.abc import Sequence

from .heroes import HEROES as HEROES
from .heroes import Hero as Hero
from .heroes import find_hero as find_hero
from .heroes import hero_named as hero_named
import dataclasses
import enum


class Buttons(enum.IntFlag):
    """Buttons names input bits for block_input, watch_input and
    Player.press."""

    # ATTACK is the primary fire button.
    ATTACK = 1
    # JUMP is the jump key, Space by default (IN_MANTLE). Blocking it stops
    # the native jump and mantle; the jumping client still predicts the jump
    # and is corrected.
    JUMP = 1 << 48
    # CROUCH is the crouch key, Ctrl by default.
    CROUCH = 1 << 2
    # DASH is the dash key, Shift by default (IN_INNATE_1).
    DASH = 1 << 44
    # USE is the engine's +use button, which no action in the key settings
    # sends. The client answers the interact key, E by default, itself.
    USE = 1 << 5
    # ALT_FIRE is the zoom and alternate fire button, right mouse by default.
    ALT_FIRE = 1 << 11
    # RELOAD is the reload key.
    RELOAD = 1 << 13
    # MELEE is the light melee key, Q by default.
    MELEE = 1 << 32
    # ABILITY1 to ABILITY3 are the hero's first three ability keys.
    ABILITY1 = 1 << 33
    ABILITY2 = 1 << 34
    ABILITY3 = 1 << 35
    # ULTIMATE is the hero's ultimate ability key, the fourth.
    ULTIMATE = 1 << 36
    # ITEM1 to ITEM4 are the hero's four active item keys.
    ITEM1 = 1 << 37
    ITEM2 = 1 << 38
    ITEM3 = 1 << 39
    ITEM4 = 1 << 40
    # PARRY is the melee parry button.
    PARRY = 1 << 42
    # SPEC_NEXT to SPEC_TOGGLE_TEAM are the buttons a player's client sends in
    # place of the others while they spectate, with no hero of their own in
    # play: SPEC_NEXT and SPEC_PREV cycle the watched player, SPEC_MODE changes
    # the camera mode, and SPEC_TOGGLE_TEAM is the jump key, Space by default.
    SPEC_NEXT = 1 << 49
    SPEC_PREV = 1 << 50
    SPEC_MODE = 1 << 51
    SPEC_TOGGLE_TEAM = 1 << 52


class Layers(enum.IntFlag):
    """Layers names collision layers for trace, as bits."""

    # SOLID is the world and solid objects, without clips, the sky or foliage.
    SOLID = 1
    # HITBOX is the hit boxes of heroes and units.
    HITBOX = 1 << 1
    # TRIGGER is invisible volumes that react to touch.
    TRIGGER = 1 << 2
    # SKY is the map's sky.
    SKY = 1 << 3
    # PLAYER_CLIP is walls that only stop heroes.
    PLAYER_CLIP = 1 << 4
    # NPC_CLIP is walls for units that are not players, and invisible walls.
    NPC_CLIP = 1 << 5
    # PLAYER is player-controlled heroes.
    PLAYER = 1 << 18
    # NPC is units that are not players.
    NPC = 1 << 19
    # STATIC_LEVEL is every fixed shape of the map. Besides what SOLID finds it
    # has foliage and windows, and also the clips and the sky, which stop a
    # line in empty air. Exclude SKY, PLAYER_CLIP and NPC_CLIP to leave those
    # out.
    STATIC_LEVEL = 1 << 30
    # HERO, TROOPER and BUILDING are those units' bodies.
    HERO = 1 << 37
    TROOPER = 1 << 38
    BUILDING = 1 << 40


# Service answers the host's calls to one service the mod serves: the
# method's name and payload in, the answer out. An exception becomes the
# call's error.
type Service = Callable[[str, bytes], bytes]

# _commands maps each registered command name to its handler.
_commands: dict[str, Callable[[Player, str], object]] = {}

# _services maps each service the mod serves to its handler.
_services: dict[str, Service] = {}

# Each list runs in registration order.
_starts: list[Callable[[list[str]], object]] = []
_frames: list[Callable[[FrameEvent], object]] = []
_chats: list[Callable[[ChatEvent], object]] = []
_joins: list[Callable[[PlayerJoinedEvent], object]] = []
_leaves: list[Callable[[PlayerLeftEvent], object]] = []
_aways: list[Callable[[PlayerAwayEvent], object]] = []
_returns: list[Callable[[PlayerReturnedEvent], object]] = []
_worlds: list[Callable[[str], object]] = []
_inputs: list[Callable[[Player, Buttons, Buttons], object]] = []
_restoreds: list[Callable[[Player, str | None], object]] = []
_npcs_restoreds: list[Callable[[str | None], object]] = []
_damages: list[Callable[[DamageEvent], DamageResult | None]] = []
_damageds: list[Callable[[DamagedEvent], object]] = []
_pings: list[Callable[[PingEvent], PingResult | None]] = []
_kills: list[Callable[[KillEvent], object]] = []
_ability_casts: list[Callable[[AbilityCastEvent], object]] = []
_heals: list[Callable[[HealEvent], object]] = []
_levels: list[Callable[[LevelEvent], object]] = []
_melees: list[Callable[[MeleeEvent], object]] = []
_parries: list[Callable[[ParryEvent], object]] = []
_modifier_events: dict[str, list[Callable[[ModifierFiredEvent], object]]] = {}
_launches: list[Callable[[LaunchEvent], object]] = []
_impacts: list[Callable[[ImpactEvent], object]] = []
_landeds: list[Callable[[LandedEvent], object]] = []
_setting_changes: list[Callable[[Player, str, str], object]] = []
_language_changes: list[Callable[[Player, str], object]] = []

_spawns: list[Callable[[Player, Pawn], object]] = []

# _RESPAWNED is the game's modifier event for a hero entering play.
_RESPAWNED = "PLAYER_RESPAWNED"

# _asked holds the events the mod asked the host for, or None before it starts.
_asked: StartResult | None = None


def _warn_late(name: str, wants: Callable[[StartResult], bool]) -> None:
    """_warn_late logs that a handler registered with the named function never
    runs, when the mod started without asking for its event. The host sends
    some events only to a mod that asks for them, once, as it starts."""
    if _asked is not None and not wants(_asked):
        log(
            f"{name} was called after the mod started and has no effect:"
            " call it as the mod loads or in on_start"
        )


# _frame_count counts frames, so _spawned_at can tell one frame's events apart.
_frame_count = 0

# _spawned_at maps each slot to the frame the spawn handlers last heard of its
# hero; the game repeats the event as a player's hero is built.
_spawned_at: dict[int, int] = {}

# _roster is the player list the host last reported, or None before one.
_roster: list[Connection] | None = None


# _MAX_SLOT is above every player slot and below every Steam ID.
_MAX_SLOT = 0xFFFF


def connection(player: Player | int) -> Connection | None:
    """connection returns the connection of one player, given the player,
    their slot or their Steam ID: their name, Steam ID, whether they are a bot
    and whether they finished joining. A number above 65535 is a Steam ID. It
    returns None when nobody holds the slot or the account is not connected.
    Its player field is the Player to call."""
    held = _roster if _roster is not None else players()
    if isinstance(player, int) and player > _MAX_SLOT:
        return next((c for c in held if c.steam_id == player), None)
    slot = player if isinstance(player, int) else player.slot
    return next((c for c in held if c.player.slot == slot), None)


def players() -> list[Connection]:
    """players lists the occupied player slots in slot order. It answers from
    the roster the host last reported, and asks the host until a report
    arrives."""
    if _roster is not None:
        return list(_roster)
    response = _call("Players", "Empty", {}, "PlayersResponse")
    if response is None:
        return []
    return response["players"]


# _player_watchers hear each player list the host reports.
_player_watchers: list[Callable[[list[Connection]], object]] = []


def _watch_players(watcher: Callable[[list[Connection]], object]) -> None:
    """_watch_players calls watcher with each player list the host reports,
    and at once with the last one when a report already arrived."""
    _player_watchers.append(watcher)
    if _roster is not None:
        watcher(_roster)


# Cast keeps a mode's players: one member for each human who finished
# joining, made by the mode's join and ended by its leave. Members are keyed
# by slot and connection generation, so a reconnect is a leave and a join.
# Cast updates membership from host player events on the next frame and avoids
# scanning the player list when nothing changed.
#
# Each member can declare a target state (hero, team, and respawn delay),
# either shared across all members or computed per frame from the member's
# state. If the target omits a hero but the game places the player on a team
# without one, Cast assigns a hero so the player is not stuck unseated. On each
# frame, Cast compares the target state with the member's live hero, retries at
# most once per second while they differ, and stops once they match. This is a
# reconciliation loop: dropped or rejected requests are retried automatically
# rather than reported as errors.
#
# Each frame costs one pawn lookup per member, which the mode can read back
# through Cast.pawn instead of querying the game again.


@dataclasses.dataclass(frozen=True, slots=True, kw_only=True)
class Want:
    """Want is what a member's hero should be; each field it leaves None is
    free."""

    # hero seats the member on a hero: its name as players know it or as the
    # game does, such as "Calico" or "hero_nano", its id, or "any" for the
    # hero they have or else a random one. "free" leaves the hero to the player
    # and the game. None does too, but a human who stands on a team without a
    # hero then gets a random one.
    hero: str | int | None = None
    # team is the team, 2 or 3, to seat the member on. Without one a member
    # keeps their hero's team, or else joins the side with fewer members.
    team: int | None = None
    # respawn is the seconds a fallen hero waits before Cast asks for it back.
    respawn: float | None = None


# _CHANGE_SECONDS is how long Cast leaves a member without a hero after they
# had one, or after they joined when their hero is free. The game's own
# Change Hero removes the hero before it spawns the new one, and seating the
# member in that gap would override their pick.
_CHANGE_SECONDS = 3.0

# _NO_WANT leaves a member's hero free.
_NO_WANT = Want()


@dataclasses.dataclass(slots=True)
class _Seat[M]:
    """_Seat is one member with what Cast last saw of their hero."""

    # connection is the member's connection as the host last reported it.
    connection: Connection
    member: M
    # joined_at is when the member joined, or was last away.
    joined_at: float
    # pawn is the member's hero this frame.
    pawn: Pawn | None = None
    alive: bool = False
    # fell_at is when Cast last saw the hero fall.
    fell_at: float = -math.inf
    # hero is the member's hero last frame, or 0 without one.
    hero: int = 0
    # hero_lost_at is when the member last went from a hero to none.
    hero_lost_at: float = -math.inf
    # asked_at is when Cast last asked the game for the want.
    asked_at: float = -math.inf
    # refused is the member's hero that the game last would not seat on the
    # team they want, or 0.
    refused: int = 0


class Cast[M]:
    """Cast keeps one member of type M per human player.

    join makes the member for a human who finished joining, and leave ends a
    member whose connection left the slot. want is what every member wants,
    or a function that returns what one member wants now; Cast calls it once
    per member each frame, so it should return a want it keeps rather than
    make a new one. bots says what to do with a bot: "skip" leaves it out of
    the cast, "join" makes it a member as a human is, and "kick" asks the
    server to remove it, once per connection."""

    def __init__(
        self,
        join: Callable[[Connection], M],
        *,
        leave: Callable[[M, Connection], object] | None = None,
        want: Want | Callable[[M], Want] = _NO_WANT,
        bots: Literal["skip", "join", "kick"] = "skip",
    ) -> None:
        self._join = join
        self._leave = leave
        self._want = want
        self._bots = bots
        # _seats holds each member by slot, in the order they joined.
        self._seats: dict[int, _Seat[M]] = {}
        # _kicked holds the connection generation each kicked bot's slot had.
        self._kicked: dict[int, int] = {}
        # _reported is the player list the host reported since the last frame.
        self._reported: list[Connection] | None = None
        # _random draws the hero for "any". It is the cast's own, seeded when
        # the mod makes the cast, because a host older than this library may
        # start the shared generator from the same seed in every instance.
        self._random = random.Random()
        _watch_players(self._report)

    @property
    def size(self) -> int:
        """size is the number of members."""
        return len(self._seats)

    def members(self) -> list[M]:
        """members lists the members in the order they joined."""
        return [seat.member for seat in self._seats.values()]

    def get(self, player: Player) -> M | None:
        """get returns the member in player's slot, if any."""
        seat = self._seats.get(player.slot)
        return None if seat is None else seat.member

    def pawn(self, player: Player) -> Pawn | None:
        """pawn returns the member's hero as Cast read it this frame."""
        seat = self._seats.get(player.slot)
        return None if seat is None else seat.pawn

    def frame(self, seconds: float) -> None:
        """frame settles the joins and leaves reported since the last frame,
        reads each member's hero, and retries applying any desired state that has
        not taken effect yet at most once per second. seconds is the game clock."""
        if self._reported is not None:
            self._settle(self._reported, seconds)
            self._reported = None
        for seat in self._seats.values():
            self._reconcile(seat, seconds)

    def _report(self, players: list[Connection]) -> None:
        self._reported = players

    def _settle(self, players: list[Connection], now: float) -> None:
        """_settle ends the members whose connection left and makes the new
        ones, joined at now."""
        # A member leaves when their slot empties or a new connection takes it.
        present = {c.player.slot: c for c in players}
        for slot, seat in list(self._seats.items()):
            connection = present.get(slot)
            if connection is not None and connection.generation == seat.connection.generation:
                seat.connection = connection
                continue
            del self._seats[slot]
            if self._leave is not None:
                self._leave(seat.member, seat.connection)

        # A human who finished joining becomes a member, and a bot as the
        # policy says.
        for connection in players:
            slot = connection.player.slot
            if not connection.ready or slot in self._seats:
                continue
            if connection.bot and self._bots != "join":
                if self._bots == "kick":
                    self._kick(connection)
                continue
            self._seats[slot] = _Seat(connection, self._join(connection), now)

    def _kick(self, connection: Connection) -> None:
        """_kick asks the server to remove a bot, once per connection."""
        slot = connection.player.slot
        if self._kicked.get(slot) == connection.generation:
            return
        self._kicked[slot] = connection.generation
        server_command(f'kick "{connection.name}"')

    def _reconcile(self, seat: _Seat[M], now: float) -> None:
        """_reconcile reads a member's hero and asks for the part of the want
        it lacks."""
        # Note when the hero falls.
        pawn = seat.connection.player.pawn()
        alive = pawn is not None and pawn.hero != 0 and pawn.health > 0
        if seat.alive and not alive:
            seat.fell_at = now
        seat.pawn = pawn
        seat.alive = alive

        # The game refuses to seat a player who is away, so leave their hero
        # until they return.
        if seat.connection.away:
            seat.joined_at = now
            return

        # Note when a member who had a hero is left without one, so a hero
        # change the game is making finishes before Cast seats them again.
        had = 0 if pawn is None else pawn.hero
        if had == 0 and seat.hero != 0:
            seat.hero_lost_at = now
        seat.hero = had
        changing = had == 0 and now - seat.hero_lost_at < _CHANGE_SECONDS

        # Ask at most once a second, first for the seat, then for the hero
        # back.
        if now - seat.asked_at < 1 or changing:
            return
        want = self._want if isinstance(self._want, Want) else self._want(seat.member)
        hero = want.hero
        if hero is None:
            hero = self._stranded(seat, now)
        elif hero == "free":
            hero = None
        if hero is not None and not self._seated(seat, want, hero):
            seat.asked_at = now
            self._seat(seat, want, hero)
        elif (
            want.respawn is not None
            and pawn is not None
            and pawn.hero != 0
            and not alive
            and now - seat.fell_at >= want.respawn
        ):
            seat.asked_at = now
            seat.connection.player.respawn()

    def _stranded(self, seat: _Seat[M], now: float) -> Literal["any"] | None:
        """_stranded returns "any" for a human whose hero is free when the
        game has left them on a team without one for _CHANGE_SECONDS since
        they joined, and otherwise leaves the hero free. Such a pawn never
        gets a hero on its own, while a player who just joined and still
        chooses one has no pawn and a spectator stands on team 1. A spectator
        who joins a team has a pawn while they pick, so a mode that lets them
        wants "free". A bot is left to the game, which seats it."""
        pawn = seat.pawn
        heroless = pawn is not None and pawn.hero == 0 and pawn.team in (2, 3)
        if heroless and not seat.connection.bot and now - seat.joined_at >= _CHANGE_SECONDS:
            return "any"
        return None

    def _seated(self, seat: _Seat[M], want: Want, hero: str | int) -> bool:
        """_seated reports whether the member's hero shows the hero and team
        they want."""
        # A member needs a hero on the team they want before the hero counts.
        pawn = seat.pawn
        if pawn is None or pawn.hero == 0:
            return False
        if want.team is not None and pawn.team != want.team:
            return False
        if hero == "any":
            return True

        # A name outside the released heroes, such as one the game added
        # since, is met by whatever hero the game gave for it.
        if isinstance(hero, int):
            return pawn.hero == hero
        known = hero_named(hero)
        return known is None or pawn.hero == known.id

    def _seat(self, seat: _Seat[M], want: Want, hero: str | int) -> None:
        """_seat assigns the member to the given hero and team."""
        # Any hero keeps the one the member has, unless the game refused to seat
        # it, or else takes a random one.
        had = 0 if seat.pawn is None else seat.pawn.hero
        pick = hero
        if hero == "any":
            pick = had if had not in (0, seat.refused) else self._random.choice(HEROES).name
        team = want.team if want.team is not None else self._side(seat)
        if seat.connection.player.select_hero(pick, team) is not None:
            seat.refused = 0
        elif pick == had:
            seat.refused = had

    def _side(self, seat: _Seat[M]) -> int:
        """_side is the team a member joins: their hero's, or the one with
        fewer heroes."""
        # A hero keeps its team. The game puts each connecting player on a
        # team before they have a hero, so a member without one is counted
        # afresh.
        pawn = seat.pawn
        if pawn is not None and pawn.hero != 0 and pawn.team in (2, 3):
            return pawn.team
        amber = sapphire = 0
        for other in self._seats.values():
            if other is seat or other.pawn is None or other.pawn.hero == 0:
                continue
            if other.pawn.team == 2:
                amber += 1
            if other.pawn.team == 3:
                sapphire += 1
        return 3 if sapphire < amber else 2



# Seating keeps each player the mod seats on the hero and team requested.
# seat records what one player should have, and an internal Cast retries the
# assignment until the player's hero matches it, and reapplies it after a hero
# change. The same Cast respawns fallen heroes after the respawn delay. It starts
# with the first seat or respawn delay, so a mod that uses neither pays nothing.

# _seated holds what each seated player wants by slot, with the generation of
# the connection it was asked for, so a wish never passes to the next player
# in the slot.
_seated: dict[int, tuple[int, Want]] = {}

# _quiet holds, by slot, the game clock until which a seat asks for nothing:
# while a hero just selected may load, or with no end once the player spectates.
_quiet: dict[int, float] = {}

# _seat_clock is the game clock of the seating Cast's last frame.
_seat_clock = 0.0

# _unseated is the want of a player the mod did not seat: only the respawn
# delay. Their hero is their own, or another Cast's, to pick.
_unseated = Want(hero="free")

# _seating is the Cast that seats players, once the mod uses seating.
_seating: Cast[Connection] | None = None


def _seat_want(member: Connection) -> Want:
    """_seat_want returns what the seating Cast's member wants now."""
    held = _seated.get(member.player.slot)
    if held is None or held[0] != member.generation:
        return _unseated
    if _seat_clock < _quiet.get(member.player.slot, 0.0):
        return Want(hero="free")
    return held[1]


def _seat_left(member: Connection, connection: Connection) -> None:
    """_seat_left forgets the wish of a seated player who left."""
    held = _seated.get(member.player.slot)
    if held is not None and held[0] == member.generation:
        del _seated[member.player.slot]
        _quiet.pop(member.player.slot, None)


def _seat_of(player: Player) -> tuple[int, Want] | None:
    """_seat_of returns the player's seat, or None when the mod did not seat
    them or seated another connection."""
    held = _seated.get(player.slot)
    if held is None:
        return None
    connected = connection(player)
    return held if connected is not None and held[0] == connected.generation else None


def _selected(player: Player, hero: int, team: int) -> None:
    """_selected keeps a seated player on the hero and team select_hero just
    gave them, so the last call to name a hero decides it. A part the seat
    left open stays open: "any" hero, or no team. The Cast then waits a
    second, as it does after a selection of its own, before it asks for a hero
    that has not spawned."""
    # Change what the seat names.
    held = _seat_of(player)
    if held is None:
        return
    want = held[1]
    if want.hero != "any":
        want = dataclasses.replace(want, hero=hero)
    if want.team is not None:
        want = dataclasses.replace(want, team=team)
    _seated[player.slot] = (held[0], want)
    _quiet[player.slot] = _seat_clock + 1.0


def _spectated(player: Player) -> None:
    """_spectated leaves a seated player with the spectators spectate just
    moved them to, until the mod calls seat or select_hero for them."""
    if _seat_of(player) is not None:
        _quiet[player.slot] = math.inf


def _start_seating() -> None:
    """_start_seating makes the seating Cast and runs it with the mod's
    frames. Bots are members, so the mod can seat one and the respawn delay
    brings theirs back too."""
    global _seating
    if _seating is not None:
        return
    cast = Cast[Connection](lambda connection: connection, leave=_seat_left, want=_seat_want, bots="join")
    _seating = cast
    _frames.append(_seat_frame)


def _seat_frame(event: FrameEvent) -> None:
    """_seat_frame runs the seating Cast for one frame."""
    global _seat_clock
    _seat_clock = event.time_seconds
    if _seating is not None:
        _seating.frame(event.time_seconds)


class _PlayerMethods:
    def connection(self: Player) -> Connection | None:
        """connection returns the player's connection: their name, Steam ID,
        whether they are a bot and whether they finished joining. It returns
        None when nobody holds the slot."""
        return connection(self)

    def seat(self: Player, *, hero: str | int = "any", team: int | None = None) -> bool:
        """seat gives the player a hero on a team, skipping the game's team
        and hero screens. Call it as the player joins:

            @modlock.on_player_join
            def joined(event: modlock.PlayerJoinedEvent) -> None:
                event.connection.player.seat(hero="haze", team=2)

        hero is the hero's name as players know it or as the game does, such
        as "Calico" or "hero_nano", its id, or "any" for the hero the player
        has or else a random one. team is 2 or 3; without one the player
        keeps their hero's team or joins the side with fewer heroes.

        The hero spawns on a later frame and triggers on_spawn. The library
        retries the assignment until the player is seated, and reapplies it if
        the player changes hero, so a call made before the game is ready is not
        lost. Calling seat again replaces the previous assignment, and the
        assignment clears when the player leaves. Returns False if the player
        slot is empty."""
        held = connection(self)
        if held is None:
            return False
        _seated[self.slot] = (held.generation, Want(hero=hero, team=team, respawn=_unseated.respawn))
        _quiet.pop(self.slot, None)
        _start_seating()
        return True


def set_respawn_delay(seconds: float | None) -> None:
    """set_respawn_delay brings every fallen hero back after seconds, in
    place of the game's own respawn time. None leaves fallen heroes to the
    game again."""
    global _unseated
    _unseated = Want(hero="free", respawn=seconds)
    for slot, (generation, want) in _seated.items():
        _seated[slot] = (generation, dataclasses.replace(want, respawn=seconds))
    _start_seating()


def set_orbit_camera(player: Player, enabled: bool) -> bool:
    """set_orbit_camera gives the player's hero the hideout's orbit camera,
    zoomed with the wheel, or returns the normal camera. The hideout HUD
    replaces the game HUD while it is on. It returns False when the player has
    no hero or a call fails.

    The pawn's networked m_bInHideoutZone moves its client to the hideout
    view, and the wheel zooms only while the pawn holds
    MODIFIER_STATE_HIDEOUT_ZONE, since the server ignores orbit_camera_in and
    orbit_camera_out without it."""
    pawn = player.pawn()
    if pawn is None or pawn.entity == 0:
        return False
    flag = write_field(pawn.entity, "CCitadelPlayerPawn", "m_bInHideoutZone", "bool", enabled)
    zoom = hold_modifier_state(pawn.entity, "MODIFIER_STATE_HIDEOUT_ZONE", enabled)
    return flag and zoom


# _SCORES names the host service that keeps scores.
_SCORES = "scores"

# BoardWindow is a span of time a board keeps standings for, in UTC; a week
# starts Monday.
type BoardWindow = Literal["all_time", "day", "week"]


@dataclasses.dataclass(frozen=True, slots=True, kw_only=True)
class ScorePlayer:
    """ScorePlayer is a connection enrolled for reporting."""

    slot: int
    steam_id: int
    generation: int
    proof: str


def _score_identity(player: Connection) -> dict[str, int]:
    return {"slot": player.player.slot, "steam_id": player.steam_id, "generation": player.generation}


def bind_score_player(player: Connection) -> ScorePlayer | None:
    """bind_score_player enrolls a live connection for reporting after it leaves."""
    payload = wire.encode(_SCHEMA, "ScoreConnection", _score_identity(player))
    reply = call_service(_SCORES, "Bind", payload)
    return ScorePlayer(**wire.decode(_SCHEMA, "ScoreConnection", reply)) if reply is not None else None


type ScoreDone = Callable[[str | None], object]


@dataclasses.dataclass(frozen=True, slots=True, kw_only=True)
class MatchPlace:
    """MatchPlace is one player's finishing place in a match, 1 for the
    winner."""

    player: ScorePlayer
    place: int
    # value is the player's score in the match, for a board that keeps one.
    value: float = 0


@dataclasses.dataclass(frozen=True, slots=True, kw_only=True)
class BoardMember:
    """BoardMember is one player of a team's row."""

    steam_id: int
    name: str


@dataclasses.dataclass(frozen=True, slots=True, kw_only=True)
class BoardRow:
    """BoardRow is one player's place on a board, or a team's on a board that
    ranks teams: its members then, ordered by SteamID64, with steam_id and
    name the first member's."""

    rank: int
    steam_id: int
    name: str
    value: int
    tiebreak: int
    count: int
    members: list[BoardMember]


@dataclasses.dataclass(frozen=True, slots=True, kw_only=True)
class BoardPage:
    """BoardPage is a page of a board."""

    # rows are the standings in rank order.
    rows: list[BoardRow]
    # player is the asked player's row, when they hold a standing.
    player: BoardRow | None


def report_score(
    player: ScorePlayer,
    board: str,
    value: float,
    done: ScoreDone,
    *,
    partition: Mapping[str, str] | None = None,
    tiebreak: float = 0,
    key: str | None = None,
    earned_at: float = 0,
    evidence: str | None = None,
    teammates: Sequence[ScorePlayer] = (),
) -> None:
    """report_score reports an enrolled player's result and answers on a later frame.

    teammates are the scoring player's teammates on a board that ranks teams,
    each enrolled with bind_score_player: the board's team size less one.
    """
    report = wire.encode(
        _SCHEMA,
        "ScoreReport",
        {
            "board": board,
            "player": Player(player.slot),
            "connection": dataclasses.asdict(player),
            "value": _int64(value),
            "tiebreak": _int64(tiebreak),
            "partition": partition,
            "key": key,
            "earned_at_unix_millis": _int64(earned_at),
            "evidence": evidence,
            "teammates": [
                {"player": Player(teammate.slot), "connection": dataclasses.asdict(teammate)}
                for teammate in teammates
            ],
        },
    )
    call_service_later(_SCORES, "Report", report, lambda _, err, __: done(err))


def report_match(
    board: str,
    places: list[MatchPlace],
    done: ScoreDone,
    *,
    partition: Mapping[str, str] | None = None,
    key: str | None = None,
    earned_at: float = 0,
    evidence: str | None = None,
) -> None:
    """report_match reports every enrolled participant's place and answers on a later frame."""
    report = wire.encode(
        _SCHEMA,
        "MatchReport",
        {
            "board": board,
            "places": [
                {"player": Player(p.player.slot), "connection": dataclasses.asdict(p.player),
                 "place": p.place, "value": _int64(p.value)}
                for p in places
            ],
            "partition": partition,
            "key": key,
            "earned_at_unix_millis": _int64(earned_at),
            "evidence": evidence,
        },
    )
    call_service_later(_SCORES, "Match", report, lambda _, err, __: done(err))


def read_board(
    board: str,
    done: Callable[[BoardPage | None, str | None], object],
    *,
    partition: Mapping[str, str] | None = None,
    window: BoardWindow | None = None,
    offset: int = 0,
    limit: int = 0,
    player: Connection | None = None,
    teammates: Sequence[Connection] = (),
) -> None:
    """read_board reads a page and the optional connected viewer's row on a later frame.

    teammates name the player's teammates on a board that ranks teams, so the
    page's player row is their team's; each is in the game now.
    """
    query = wire.encode(
        _SCHEMA,
        "BoardQuery",
        {
            "board": board, "partition": partition, "window": window, "offset": offset, "limit": limit,
            "player": player.player if player is not None else None,
            "connection": _score_identity(player) if player is not None else None,
            "teammates": [
                {"player": teammate.player, "connection": _score_identity(teammate)}
                for teammate in teammates
            ],
        },
    )

    def finish(reply: bytes | None, err: str | None, _failure: ServiceFailure) -> None:
        if reply is None:
            done(None, err)
            return
        page = wire.decode(_SCHEMA, "BoardPage", reply)
        standing = page["player"]
        done(
            BoardPage(
                rows=[_board_row(row) for row in page["rows"]],
                player=_board_row(standing) if standing is not None else None,
            ),
            None,
        )

    call_service_later(_SCORES, "Read", query, finish)


def _board_row(standing: dict[str, Any]) -> BoardRow:
    """_board_row converts a decoded standing to its row."""
    members = [BoardMember(**member) for member in standing.pop("members")]
    return BoardRow(**standing, members=members)


def _int64(value: float) -> int:
    """_int64 converts a number to the int64 a report carries, rounding a
    fraction half up."""
    return math.floor(value + 0.5)


def serve(service: str) -> Callable[[Service], Service]:
    """serve answers the host's calls to service with the decorated handler,
    replacing its earlier handler."""

    def register(handler: Service) -> Service:
        _services[service] = handler
        return handler

    return register


def command[F: Callable[[Player, str], object]](name: str) -> Callable[[F], F]:
    """command calls the decorated handler when a player types /name in chat
    or their client sends the console command name to the server. The
    handler runs with the next server frame, before the frame handlers, and
    receives the text after the name, trimmed of surrounding spaces.
    Registering a name again replaces its handler.

    Annotate the handler's parameters, since a checker and an editor's
    completion read their types from there:

        @modlock.command("hello")
        def hello(player: modlock.Player, args: str) -> None: ...
    """

    def register(handler: F) -> F:
        _commands[name] = handler
        return handler

    return register


def on_start[F: Callable[[list[str]], object]](handler: F) -> F:
    """on_start calls handler once when the server starts the mod, with the
    words after -- on the modlock dev or play command line.

    Annotate the handler's parameters, since a checker and an editor's
    completion read their types from there:

        @modlock.on_start
        def start(args: list[str]) -> None: ...
    """
    _starts.append(handler)
    return handler


def on_frame[F: Callable[[FrameEvent], object]](handler: F) -> F:
    """on_frame calls handler once per server frame.

    Annotate the handler's parameters, since a checker and an editor's
    completion read their types from there:

        @modlock.on_frame
        def frame(event: modlock.FrameEvent) -> None: ...
    """
    _frames.append(handler)
    return handler


class Timer:
    """Timer is one scheduled callback. Time is the game's, so a paused game
    holds its timers. A tick is 1/64 second."""

    def __init__(self) -> None:
        # finished reports whether the timer ran its last time or was
        # cancelled.
        self.finished = False

    def cancel(self) -> None:
        """cancel stops the timer; it does nothing once the timer is finished."""
        self.finished = True


class _Entry(Timer):
    """_Entry is a Timer the clock keeps until it finishes."""

    def __init__(self, delay: float, run: Callable[[], float | None]) -> None:
        super().__init__()
        self.delay = delay
        # run returns the seconds before the entry's next run, or None after
        # its last.
        self.run = run
        # at is the game time the entry next runs. It is unset until started,
        # which waits for the clock when the entry came before the first frame.
        self.started = _now is not None
        self.at = 0.0 if _now is None else _now + delay


# _now is the game time of the latest frame, None before the first.
_now: float | None = None

# _entries are the timers that have not finished, in creation order.
_entries: list[_Entry] = []


# ServiceDone ends one call_service_later: with the reply and no error, or
# with no reply, the error and the failure that says why.
type ServiceDone = Callable[[bytes | None, str | None, ServiceFailure], object]

# _waiting maps each started service call's number to the function its end
# runs.
_waiting: dict[int, ServiceDone] = {}


def call_service_later(
    service: str, method: str, payload: bytes, done: ServiceDone, timeout: float = 0.0
) -> None:
    """call_service_later calls method of a service the host provides and
    returns at once; done runs in a later frame with the answer, or with an
    error when the service refused, the call waited past timeout seconds or
    nobody provides the service. Zero waits the host's longest, 30 seconds.
    done runs once while the mod runs; calls still waiting when the mod stops
    end with it."""
    # A call the host refuses to start ends in the next frame as well, so done
    # never runs before this returns.
    call = start_service_call(service, method, payload, int(timeout * 1000))
    if call is None:
        after(0, lambda: done(None, "the host did not start the call to " + service, "unavailable"))
        return
    _waiting[call] = done


# ConvarDone ends one query_convar_later: with the variable's value as text
# and miss "none", or with no value and the miss that says why. A miss is
# timeout (no answer in time, or one the host could not read), left (the
# player disconnected or another player took the slot), refused (the client
# has no such variable, or will not tell) or unavailable (the host could not
# ask, as for a bot or a player still joining).
type ConvarDone = Callable[[str | None, ConvarMiss], object]

# _queries maps each started console variable query's number to the function
# its end runs.
_queries: dict[int, ConvarDone] = {}

# HIDEOUT_HERO_CONVAR is the client variable that holds the hideout's hero.
HIDEOUT_HERO_CONVAR = "citadel_hideout_hero_id"


def query_convar_later(player: Player, name: str, done: ConvarDone, timeout: float = 0.0) -> None:
    """query_convar_later asks player's client for the value of its console
    variable name and returns at once; done runs in a later frame with the
    answer, once, while the mod runs. The query waits timeout seconds, at
    most 30, which zero also means."""
    # A query the host refuses to start ends in the next frame as well, so
    # done never runs before this returns.
    query = player.start_convar_query(name, max(0, int(timeout * 1000)))
    if query is None:
        after(0, lambda: done(None, "unavailable"))
        return
    _queries[query] = done


def preferred_hero_later(
    player: Player, done: Callable[[int | None], object], timeout: float = 10.0
) -> None:
    """preferred_hero_later finds the hero player last chose in their
    hideout, the one the game's own hero picker starts on, as the identifier
    select_hero takes, and returns at once. done runs in a later frame with
    the hero, or with None when the client gives no hero in time, so the mod
    leaves the player to choose. Select only for a player who picked no hero
    while the client answered:

        preferred_hero_later(
            player,
            lambda hero: hero and player.pawn() is None and player.select_hero(hero, team),
        )

    Call it from on_player_return as well as on_player_join, because a
    player who reconnects returns through on_player_return.

    The query waits timeout seconds, 10 when it is zero.
    """
    query_convar_later(
        player,
        HIDEOUT_HERO_CONVAR,
        lambda value, _: done(None if value is None else _hideout_hero(value)),
        timeout if timeout > 0 else 10.0,
    )


def _hideout_hero(value: str) -> int | None:
    """_hideout_hero reads a positive hero identifier written in plain
    decimal, or returns None for anything else."""
    if not value.isascii() or not value.isdigit() or str(int(value)) != value:
        return None
    hero = int(value)
    return hero if 0 < hero <= 0xFFFFFFFF else None


def _schedule(delay: float, run: Callable[[], float | None]) -> Timer:
    entry = _Entry(delay, run)
    _entries.append(entry)
    return entry


def after(seconds: float, fn: Callable[[], object]) -> Timer:
    """after runs fn once, seconds from now."""

    def run() -> None:
        fn()

    return _schedule(seconds, run)


def every(seconds: float, fn: Callable[[], object]) -> Timer:
    """every runs fn each seconds, keeping its cadence through a late frame."""

    def run() -> float:
        fn()
        return seconds

    return _schedule(seconds, run)


def sequence(fn: Callable[[int], float | None]) -> Timer:
    """sequence calls fn on the next frame with the number of times it has run,
    starting at 1. fn returns the seconds to wait before it runs again, or None
    to end the sequence."""
    runs = 0

    def run() -> float | None:
        nonlocal runs
        runs += 1
        return fn(runs)

    return _schedule(0, run)


def _advance_timers(seconds: float) -> None:
    """_advance_timers moves the clock to a frame and runs the timers that came
    due, at most once each and in the order they came due. A callback that
    raises ends only its own timer. A clock that runs backward, as a new map's
    does, keeps each timer's remaining delay."""
    global _now, _entries

    # Carry the timers across a clock that went back.
    if _now is not None and seconds < _now:
        shift = seconds - _now
        for entry in _entries:
            if entry.started:
                entry.at += shift
    _now = seconds

    # Start the timers made before the clock was known, then take the due ones.
    # Timers a callback makes wait for the next frame.
    for entry in _entries:
        if not entry.started:
            entry.started = True
            entry.at = seconds + entry.delay
    due = [entry for entry in _entries if not entry.finished and entry.at <= seconds]
    due.sort(key=lambda entry: entry.at)

    for entry in due:
        if entry.finished:
            continue
        try:
            wait = entry.run()
        except Exception as error:
            entry.finished = True
            log(f"timer failed: {error!r}")
            continue
        if wait is None:
            entry.finished = True
        else:
            following = entry.at + wait
            entry.at = following if following > seconds else seconds + wait

    _entries = [entry for entry in _entries if not entry.finished]


def on_world[F: Callable[[str], object]](handler: F) -> F:
    """on_world calls handler with the map's name each time a world loads,
    and at start when one already has. Objects and bots from an earlier
    world are gone by then.

    Annotate the handler's parameters, since a checker and an editor's
    completion read their types from there:

        @modlock.on_world
        def world(map: str) -> None: ...
    """
    _worlds.append(handler)
    return handler


def on_input[F: Callable[[Player, Buttons, Buttons], object]](handler: F) -> F:
    """on_input calls handler with the watched buttons a player pressed and
    released before the next frame. A button is held from its press until
    its release.

    Annotate the handler's parameters, since a checker and an editor's
    completion read their types from there:

        @modlock.on_input
        def input(player: modlock.Player, pressed: modlock.Buttons, released: modlock.Buttons) -> None: ...
    """
    _inputs.append(handler)
    return handler


def on_restored[F: Callable[[Player, str | None], object]](handler: F) -> F:
    """on_restored calls handler when a player's Player.restore_hero ends:
    the error is None once the target held for a second, or says why it did
    not.

    Annotate the handler's parameters, since a checker and an editor's
    completion read their types from there:

        @modlock.on_restored
        def restored(player: modlock.Player, error: str | None) -> None: ...
    """
    _restoreds.append(handler)
    return handler


def on_npcs_restored[F: Callable[[str | None], object]](handler: F) -> F:
    """on_npcs_restored calls handler when restore_npcs ends: the error is
    None once the map holds every target, or says why it does not.

    Annotate the handler's parameters, since a checker and an editor's
    completion read their types from there:

        @modlock.on_npcs_restored
        def restored(error: str | None) -> None: ...
    """
    _npcs_restoreds.append(handler)
    return handler


def on_damage[F: Callable[[DamageEvent], DamageResult | None]](handler: F) -> F:
    """on_damage calls handler before each hit lands, so it can block the
    hit or change its damage. Later handlers see the earlier ones'
    amount.

    Annotate the handler's parameters, since a checker and an editor's
    completion read their types from there:

        @modlock.on_damage
        def damage(hit: modlock.DamageEvent) -> modlock.DamageResult | None: ...
    """
    _warn_late("on_damage", lambda asked: asked.damage)
    _damages.append(handler)
    return handler


def on_ping[F: Callable[[PingEvent], PingResult | None]](handler: F) -> F:
    """on_ping calls handler with each ping a player sends, from the comms
    wheel, a quick ping key, the map or an ability, before anyone sees it,
    so it can block the ping or mute its voice line. A blocked ping reaches
    nobody, the sender included; the players a handler lists in mute_voice,
    by slot, get it without its voice line. The handler runs inside the
    server's ping, so it decides at once and defers other work to a frame.

    Annotate the handler's parameters, since a checker and an editor's
    completion read their types from there:

        @modlock.on_ping
        def ping(ping: modlock.PingEvent) -> modlock.PingResult | None: ...
    """
    _warn_late("on_ping", lambda asked: asked.pings)
    _pings.append(handler)
    return handler


def on_chat[F: Callable[[ChatEvent], object]](handler: F) -> F:
    """on_chat calls handler with each chat line a player writes, commands
    included, on the next server frame.

    Annotate the handler's parameters, since a checker and an editor's
    completion read their types from there:

        @modlock.on_chat
        def chat(line: modlock.ChatEvent) -> None: ...
    """
    _warn_late("on_chat", lambda asked: asked.chat)
    _chats.append(handler)
    return handler


def on_player_join[F: Callable[[PlayerJoinedEvent], object]](handler: F) -> F:
    """on_player_join calls handler once for each player the mod serves when
    they are ready: a human who finished joining, a bot once added, and at
    start each player already in the game.

    Annotate the handler's parameters, since a checker and an editor's
    completion read their types from there:

        @modlock.on_player_join
        def join(joined: modlock.PlayerJoinedEvent) -> None: ...
    """
    _warn_late("on_player_join", lambda asked: asked.joins)
    _joins.append(handler)
    return handler


def on_player_away[F: Callable[[PlayerAwayEvent], object]](handler: F) -> F:
    """on_player_away calls handler once each time a joined human's client
    disconnects while the server holds their seat. They have not left: their
    hero and controller stay in the game, and on_player_return follows if
    they come back, so keep their seat as it stands rather than clear it.

        @modlock.on_player_away
        def away(away: modlock.PlayerAwayEvent) -> None: ...
    """
    _warn_late("on_player_away", lambda asked: asked.joins)
    _aways.append(handler)
    return handler


def on_player_return[F: Callable[[PlayerReturnedEvent], object]](handler: F) -> F:
    """on_player_return calls handler once each time an away player
    reconnects to their seat and finishes joining again, with the same
    Player, generation and hero they left.

        @modlock.on_player_return
        def back(returned: modlock.PlayerReturnedEvent) -> None: ...
    """
    _warn_late("on_player_return", lambda asked: asked.joins)
    _returns.append(handler)
    return handler


def on_player_leave[F: Callable[[PlayerLeftEvent], object]](handler: F) -> F:
    """on_player_leave calls handler once for each joined player who leaves
    the mod, with the reason the server dropped them when it gave one. A seat
    ends, and its player leaves, when a bot is removed, a human is kicked or
    released by the program that runs the host, or a human stays away past
    the game's limit; a human who only disconnects is away first. The slot
    and hero still read during the call, and afterwards Modlock kills the
    hero, keeps it down and takes the controller off its team, so the mod
    need not clear them. A player the mod stops serving leaves too, with
    disconnected false.

    Annotate the handler's parameters, since a checker and an editor's
    completion read their types from there:

        @modlock.on_player_leave
        def leave(left: modlock.PlayerLeftEvent) -> None: ...
    """
    _warn_late("on_player_leave", lambda asked: asked.joins)
    _leaves.append(handler)
    return handler


def on_spawn[F: Callable[[Player, Pawn], object]](handler: F) -> F:
    """on_spawn calls handler each time a player's hero enters play: their
    first hero after joining, and each respawn.
    The player has a hero to move, equip and read from then on, which
    on_player_join does not promise. The library hears it from the game's
    PLAYER_RESPAWNED event, before the frame handlers run.

    Annotate the handler's parameters, since a checker and an editor's
    completion read their types from there:

        @modlock.on_spawn
        def spawn(player: modlock.Player, pawn: modlock.Pawn) -> None: ...
    """
    _warn_late("on_spawn", lambda asked: _RESPAWNED in asked.modifier_events)
    _spawns.append(handler)
    return handler


def _respawned(player: Player) -> None:
    """_respawned tells the spawn handlers that the player's hero entered
    play."""
    # Skip a placeholder pawn, which has hero 0, and a hero already told of this frame.
    pawn = None if player.slot < 0 else player.pawn()
    if pawn is None or pawn.hero == 0 or pawn.health <= 0:
        return
    if _spawned_at.get(player.slot) == _frame_count:
        return
    _spawned_at[player.slot] = _frame_count
    for handler in _spawns:
        handler(player, pawn)


def on_kill[F: Callable[[KillEvent], object]](handler: F) -> F:
    """on_kill calls handler after each hit that kills a hero or a unit, before
    the next frame. The kill names both entities and the player of each: a
    slot of -1 is a unit's, or a hazard's for the attacker.

        @modlock.on_kill
        def killed(kill: modlock.KillEvent) -> None: ...
    """
    _warn_late("on_kill", lambda asked: asked.kills)
    _kills.append(handler)
    return handler


def on_heal[F: Callable[[HealEvent], object]](handler: F) -> F:
    """on_heal calls handler after each heal, before the next frame: health a
    hero or unit regained at once from an ability, an item or lifesteal.
    Regeneration calls nothing, including what abilities such as Siphon Life
    restore as regeneration, and neither do the mod's own heal and a heal at
    full health. The heal names the entity healed, the healer and ability when
    the game names them, and the player of each: a slot of -1 is a unit's, or
    no one's.

        @modlock.on_heal
        def healed(heal: modlock.HealEvent) -> None: ...
    """
    _warn_late("on_heal", lambda asked: asked.heals)
    _heals.append(handler)
    return handler


def on_level_change[F: Callable[[LevelEvent], object]](handler: F) -> F:
    """on_level_change calls handler as each hero reaches a new level, before
    the next frame.

        @modlock.on_level_change
        def leveled(change: modlock.LevelEvent) -> None: ...
    """
    _warn_late("on_level_change", lambda asked: asked.levels)
    _levels.append(handler)
    return handler


def on_melee[F: Callable[[MeleeEvent], object]](handler: F) -> F:
    """on_melee calls handler after each melee swing, before the next frame,
    with whether it was heavy and the entities it struck, none for a miss.

        @modlock.on_melee
        def swung(swing: modlock.MeleeEvent) -> None: ...
    """
    _warn_late("on_melee", lambda asked: asked.melees)
    _melees.append(handler)
    return handler


def on_parry[F: Callable[[ParryEvent], object]](handler: F) -> F:
    """on_parry calls handler after each parry that catches a melee swing,
    before the next frame, naming the hero that parried and the attacker it
    caught.

        @modlock.on_parry
        def parried(parry: modlock.ParryEvent) -> None: ...
    """
    _warn_late("on_parry", lambda asked: asked.parries)
    _parries.append(handler)
    return handler


def on_ability_cast[F: Callable[[AbilityCastEvent], object]](handler: F) -> F:
    """on_ability_cast calls handler after each ability the game executes,
    before the next frame: a hero's abilities and the items a player
    activates, at the moment the cast takes effect.

        @modlock.on_ability_cast
        def cast(event: modlock.AbilityCastEvent) -> None: ...
    """
    _warn_late("on_ability_cast", lambda asked: asked.casts)
    _ability_casts.append(handler)
    return handler


def on_modifier_event[F: Callable[[ModifierFiredEvent], object]](
    name: str,
) -> Callable[[F], F]:
    """on_modifier_event calls the decorated handler each time the game fires
    the modifier event with this EModifierEvent name, such as
    ABILITY_CAST_STARTED, PARRY_SUCCESS or PLAYER_RESPAWNED, before the next
    frame. Register before the mod starts. A name the running game lacks is
    logged once and never fires.

        @modlock.on_modifier_event("PARRY_SUCCESS")
        def parried(event: modlock.ModifierFiredEvent) -> None: ...
    """

    def register(handler: F) -> F:
        _warn_late("on_modifier_event", lambda asked: name in asked.modifier_events)
        _modifier_events.setdefault(name, []).append(handler)
        return handler

    return register


def on_damaged[F: Callable[[DamagedEvent], object]](handler: F) -> F:
    """on_damaged calls handler on the frame after each hit lands.

    Annotate the handler's parameters, since a checker and an editor's
    completion read their types from there:

        @modlock.on_damaged
        def damaged(hit: modlock.DamagedEvent) -> None: ...
    """
    _warn_late("on_damaged", lambda asked: asked.damaged)
    _damageds.append(handler)
    return handler


def on_launch[F: Callable[[LaunchEvent], object]](handler: F) -> F:
    """on_launch calls handler with each watched projectile's first frame,
    before the next frame. watch_projectiles names the projectiles.

    Annotate the handler's parameters, since a checker and an editor's
    completion read their types from there:

        @modlock.on_launch
        def launch(projectile: modlock.LaunchEvent) -> None: ...
    """
    _launches.append(handler)
    return handler


def on_impact[F: Callable[[ImpactEvent], object]](handler: F) -> F:
    """on_impact calls handler when a watched projectile strikes something,
    inside the game's impact: its calls apply before the game continues.

    Annotate the handler's parameters, since a checker and an editor's
    completion read their types from there:

        @modlock.on_impact
        def impact(hit: modlock.ImpactEvent) -> None: ...
    """
    _impacts.append(handler)
    return handler


def on_landed[F: Callable[[LandedEvent], object]](handler: F) -> F:
    """on_landed calls handler when a hero lands under the manifest's
    QuakeWorld movement, before the next frame.

    Annotate the handler's parameters, since a checker and an editor's
    completion read their types from there:

        @modlock.on_landed
        def landed(landing: modlock.LandedEvent) -> None: ...
    """
    _landeds.append(handler)
    return handler


def on_setting_changed[F: Callable[[Player, str, str], object]](handler: F) -> F:
    """on_setting_changed calls handler when a player's setting changes
    outside the mod, such as on the player's profile. The mod's own
    Player.set_setting calls do not reach it.

    Annotate the handler's parameters, since a checker and an editor's
    completion read their types from there:

        @modlock.on_setting_changed
        def changed(player: modlock.Player, key: str, value: str) -> None: ...
    """
    _setting_changes.append(handler)
    return handler


def on_player_language_changed(
    handler: Callable[[Player, str], object],
) -> Callable[[Player, str], object]:
    """on_player_language_changed calls handler when a player's effective
    language tag changes mid-session.
    """
    _language_changes.append(handler)
    return handler


def _start(event: StartEvent) -> StartResult:
    global _asked
    for handler in _starts:
        handler(event.args)
    # Timers run from frames, so the library always takes them.
    _asked = StartResult(
        frames=True,
        damage=bool(_damages),
        damaged=bool(_damageds),
        chat=bool(_chats),
        joins=bool(_joins or _leaves or _aways or _returns),
        casts=bool(_ability_casts),
        kills=bool(_kills),
        heals=bool(_heals),
        levels=bool(_levels),
        melees=bool(_melees),
        parries=bool(_parries),
        pings=bool(_pings),
        modifier_events=list(
            _modifier_events.keys() | ({_RESPAWNED} if _spawns else set())
        ),
    )
    return _asked


# UiValue is an input's new value as the host checked it.
type UiValue = str | float | bool | int | Wheel | RangeEvent | None


@dataclasses.dataclass(frozen=True, slots=True)
class _UiHandlers:
    """_UiHandlers are modlock.ui's handlers of the events its interfaces
    raise, which it registers when a mod imports it."""

    # press runs the handler of the button a player pressed, or of the layout
    # binding the press's action names.
    press: Callable[[Player, str, str], object]
    # change runs the handler of the input a player changed.
    change: Callable[[Player, str, UiValue], object]
    # act runs the handler of a game action a player used.
    act: Callable[[Player, GameAction, ActionPhase], object]
    # overlay runs the handler of a mod that follows a player's overlays.
    overlay: Callable[[Player, Overlay], object]
    # placement runs the handler of a mod that follows a player's placement.
    placement: Callable[[UiPlacementEvent], object]
    # window draws the window of a list a player's screen asks for.
    window: Callable[[UiWindowEvent], object]
    # tick advances the interface clock to each frame.
    tick: Callable[[float], object]


# _ui holds modlock.ui's handlers, or None while the mod shows no interface.
_ui: _UiHandlers | None = None


def _serve_ui(handlers: _UiHandlers) -> None:
    """_serve_ui passes presses, input changes and the frame clock to
    modlock.ui, which imports this module and so registers itself."""
    global _ui
    _ui = handlers


def _frame(event: FrameEvent) -> None:
    global _frame_count
    _frame_count += 1
    if _ui is not None:
        _ui.tick(event.time_seconds)
    _advance_timers(event.time_seconds)
    for handler in _frames:
        handler(event)


def _command(event: CommandEvent) -> CommandResult:
    # Split the command line into its name and arguments.
    name, _, args = event.line.strip().partition(" ")
    handler = _commands.get(name)
    if handler is None:
        return CommandResult(claimed=False)

    # Claim the command and run its handler with the next frame. The server
    # reads a client's commands under a CPU budget and drops the client when
    # one handler spends it; slow work in a frame only delays that frame.
    player, text = event.player, args.strip()
    after(0, lambda: handler(player, text))
    return CommandResult(claimed=True)


def _chat(event: ChatEvent) -> None:
    # The line arrives under the same CPU budget as a command, so its
    # handlers run with the next frame.
    def run() -> None:
        for handler in _chats:
            handler(event)

    after(0, run)


def _ping(event: PingEvent) -> PingResult:
    # The first handler that blocks the ping ends its dispatch; the others
    # add the players they mute its voice line for.
    mute_voice: dict[int, None] = {}
    for handler in _pings:
        result = handler(event)
        if result is None:
            continue
        if result.block:
            return PingResult(block=True)
        mute_voice.update(dict.fromkeys(result.mute_voice))
    return PingResult(block=False, mute_voice=list(mute_voice))


def _world(event: WorldEvent) -> None:
    for handler in _worlds:
        handler(event.map)


def _ui_press(event: UiPressEvent) -> None:
    # A press arrives under the same CPU budget as a command, so its handler
    # also runs with the next frame.
    ui = _ui
    if ui is not None:
        player, node, action = event.player, event.node, event.action
        after(0, lambda: ui.press(player, node, action))


def _ui_input(event: UiInputEvent) -> None:
    # A change runs with the next frame, as a press does.
    ui = _ui
    if ui is not None:
        player, node, value = event.player, event.node, event.value
        after(0, lambda: ui.change(player, node, value))


def _ui_document(event: UiDocumentEvent) -> None:
    # This library draws no document input, so no submission can end here.
    pass


def _ui_action(event: UiActionEvent) -> None:
    # A game action runs with the next frame, as a press does.
    ui = _ui
    action, phase = event.action, event.phase
    if ui is not None and action is not None and phase is not None:
        player = event.player
        after(0, lambda: ui.act(player, action, phase))


def _ui_overlay(event: UiOverlayEvent) -> None:
    # An overlay change runs with the next frame; the wire leaves out "none".
    ui = _ui
    if ui is not None:
        player, overlay = event.player, event.overlay or "none"
        after(0, lambda: ui.overlay(player, overlay))


def _ui_placement(event: UiPlacementEvent) -> None:
    # A placement runs with the next frame, as a press does.
    ui = _ui
    if ui is not None:
        after(0, lambda: ui.placement(event))


def _ui_window(event: UiWindowEvent) -> None:
    # A window runs with the next frame, as a press does.
    ui = _ui
    if ui is not None:
        after(0, lambda: ui.window(event))


def _console(method: str, payload: bytes) -> bytes:
    """_console runs one line typed at the mod's console, modlock dev's and
    modlock play's lines that start with >, and returns what Python's own
    console would show: what the line printed, then an expression's value, or
    the error's traceback. The line runs in main.py's module, so it reads and
    changes the mod's own names, and _ holds the last value."""
    scope = sys.modules["main"].__dict__
    shown = io.StringIO()
    printed, sys.stdout = sys.stdout, shown
    try:
        # An expression shows its value; anything else runs as a statement.
        code = payload.decode()
        try:
            expression = compile(code, "<console>", "eval")
        except SyntaxError:
            expression = None
        if expression is None:
            exec(compile(code, "<console>", "exec"), scope)
        else:
            value = eval(expression, scope)
            if value is not None:
                scope["_"] = value
                shown.write(repr(value))
    except Exception as error:
        # Show the error from the line's own frame down.
        frame = error.__traceback__
        shown.write("".join(traceback.format_exception(type(error), error, frame and frame.tb_next)))
    finally:
        sys.stdout = printed
    return shown.getvalue().rstrip().encode()


def _serve(event: ServiceCall) -> ServiceReply:
    handler = _services.get(event.service)
    if handler is None and event.service == "console":
        handler = _console
    if handler is None:
        raise LookupError("the mod serves no service " + event.service)
    return ServiceReply(payload=handler(event.method, event.payload))


def _damage(event: DamageEvent) -> DamageResult | None:
    amount = event.amount
    for handler in _damages:
        change = handler(dataclasses.replace(event, amount=amount))
        if change is not None and change.block:
            return DamageResult(block=True)
        if change is not None and change.amount is not None:
            amount = change.amount
    return None if amount == event.amount else DamageResult(amount=amount)


def _damaged(event: DamagedEvent) -> None:
    for handler in _damageds:
        handler(event)


def _killed(event: KillEvent) -> None:
    for handler in _kills:
        handler(event)


def _ability_cast(event: AbilityCastEvent) -> None:
    for handler in _ability_casts:
        handler(event)


def _healed(event: HealEvent) -> None:
    for handler in _heals:
        handler(event)


def _level_changed(event: LevelEvent) -> None:
    for handler in _levels:
        handler(event)


def _melee(event: MeleeEvent) -> None:
    for handler in _melees:
        handler(event)


def _parried(event: ParryEvent) -> None:
    for handler in _parries:
        handler(event)


def _modifier_fired(event: ModifierFiredEvent) -> None:
    if event.name == _RESPAWNED and _spawns:
        _respawned(event.player)
    for handler in _modifier_events.get(event.name, ()):
        handler(event)


def _input(event: InputEvent) -> None:
    for handler in _inputs:
        handler(event.player, Buttons(event.pressed), Buttons(event.released))


def _restored(event: RestoredEvent) -> None:
    for handler in _restoreds:
        handler(event.player, event.error or None)


def _npcs_restored(event: NpcsRestoredEvent) -> None:
    for handler in _npcs_restoreds:
        handler(event.error or None)


def _service_replied(event: ServiceRepliedEvent) -> None:
    done = _waiting.pop(event.call, None)
    if done is None:
        return
    if event.failure not in (None, "none"):
        done(None, event.error, event.failure)
        return
    done(event.payload, None, "none")


def _convar_answered(event: ConvarAnsweredEvent) -> None:
    # A number the mod no longer waits for is ignored.
    done = _queries.pop(event.query, None)
    if done is None:
        return
    if event.miss not in (None, "none"):
        done(None, event.miss)
        return
    done(event.value, "none")


def _launch(event: LaunchEvent) -> None:
    for handler in _launches:
        handler(event)


def _impact(event: ImpactEvent) -> None:
    for handler in _impacts:
        handler(event)


def _landed(event: LandedEvent) -> None:
    for handler in _landeds:
        handler(event)


def _setting_changed(event: SettingChangedEvent) -> None:
    for handler in _setting_changes:
        handler(event.player, event.key, event.value)


def _player_language_changed(event: PlayerLanguageChangedEvent) -> None:
    for handler in _language_changes:
        handler(event.player, event.language)


# _generations holds each slot's connection generation in the last player
# list, so a new connection in a slot gets a new Player.
_generations: dict[int, int] = {}


def _adopt(players: list[Connection]) -> list[Connection]:
    """_adopt gives each connection in a player list its slot's Player. A slot
    whose connection changed since the last list gets a new Player, so a player
    who takes a slot another left is never == the one who left and never finds
    their dictionary entry. Its contract rests on the host reporting the list
    before any event once it changed.
    """
    # Forget the Player of each slot whose connection left or was replaced.
    global _generations
    current = {c.player.slot: c.generation for c in players}
    for slot, generation in _generations.items():
        if current.get(slot) != generation:
            Player.release(slot)
    _generations = current

    # Hand each connection its slot's Player, made anew where it was released.
    adopted: list[Connection] = []
    for c in players:
        player = Player(c.player.slot)
        adopted.append(c if player is c.player else dataclasses.replace(c, player=player))
    return adopted


def _players_changed(event: PlayersChangedEvent) -> None:
    global _roster
    _roster = _adopt(event.players)
    for watcher in _player_watchers:
        watcher(_roster)


# A join and a leave run at once, so the leaving player's hero still reads.
def _player_joined(event: PlayerJoinedEvent) -> None:
    for handler in _joins:
        handler(event)


def _player_away(event: PlayerAwayEvent) -> None:
    for handler in _aways:
        handler(event)


def _player_returned(event: PlayerReturnedEvent) -> None:
    for handler in _returns:
        handler(event)


def _player_left(event: PlayerLeftEvent) -> None:
    for handler in _leaves:
        handler(event)


# _HANDLERS delivers each event to the handlers the mod registered.
_HANDLERS: dict[str, Callable[[Any], Any]] = {
    "start": _start,
    "frame": _frame,
    "command": _command,
    "chat": _chat,
    "ping": _ping,
    "world": _world,
    "ui_press": _ui_press,
    "ui_input": _ui_input,
    "ui_document": _ui_document,
    "ui_action": _ui_action,
    "ui_overlay": _ui_overlay,
    "ui_placement": _ui_placement,
    "ui_window": _ui_window,
    "serve": _serve,
    "service_replied": _service_replied,
    "convar_answered": _convar_answered,
    "damage": _damage,
    "damaged": _damaged,
    "killed": _killed,
    "ability_cast": _ability_cast,
    "healed": _healed,
    "level_changed": _level_changed,
    "melee": _melee,
    "parried": _parried,
    "modifier_fired": _modifier_fired,
    "input": _input,
    "restored": _restored,
    "npcs_restored": _npcs_restored,
    "launch": _launch,
    "impact": _impact,
    "landed": _landed,
    "setting_changed": _setting_changed,
    "player_language_changed": _player_language_changed,
    "players_changed": _players_changed,
    "player_joined": _player_joined,
    "player_away": _player_away,
    "player_returned": _player_returned,
    "player_left": _player_left,
}

_modlock.handle(lambda data: _serve_mod(_HANDLERS, data))
