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


# Service answers the host's calls to one service the mod serves: the
# method's name and payload in, the answer out. An exception becomes the
# call's error.
type Service = Callable[[str, bytes], bytes]

# _commands maps each registered command name to its handler.
_commands: dict[str, Callable[[Player, str], object]] = {}

# _services maps each service the mod serves to its handler.
_services: dict[str, Service] = {}

# _spawns are the on_spawn handlers in registration order.
_spawns: list[Callable[[Player, Pawn], object]] = []

# _RESPAWNED is the game's modifier event for a hero entering play.
_RESPAWNED = "PLAYER_RESPAWNED"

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
    # hero they have or else a random one.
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
        hero = (
            None
            if want.hero == "free"
            else (want.hero if want.hero is not None else self._stranded(seat, now))
        )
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
        gets a hero on its own, while a player still choosing one has no pawn
        and a spectator stands on team 1. A bot is left to the game, which
        seats it."""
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
        # Any hero keeps the one the member has, or else takes a random one.
        pawn = seat.pawn
        pick = hero
        if hero == "any":
            pick = pawn.hero if pawn is not None and pawn.hero != 0 else self._random.choice(HEROES).name
        team = want.team if want.team is not None else self._side(seat)
        seat.connection.player.select_hero(pick, team)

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

# _unseated is the want of a player the mod did not seat: only the respawn
# delay, with the hero left free.
_unseated: Want | None = Want(hero="free")

# _seating is the Cast that seats players, once the mod uses seating.
_seating: Cast[Connection] | None = None


def _seat_want(member: Connection) -> Want:
    """_seat_want returns what the seating Cast's member wants now."""
    held = _seated.get(member.player.slot)
    if held is not None and held[0] == member.generation:
        return held[1]
    return _unseated if _unseated is not None else _NO_WANT


def _seat_left(member: Connection, connection: Connection) -> None:
    """_seat_left forgets the wish of a seated player who left."""
    held = _seated.get(member.player.slot)
    if held is not None and held[0] == member.generation:
        del _seated[member.player.slot]


def _start_seating() -> None:
    """_start_seating makes the seating Cast and runs it with the mod's
    frames. Bots are members, so the mod can seat one and the respawn delay
    brings theirs back too."""
    global _seating
    if _seating is not None:
        return
    cast = Cast[Connection](lambda connection: connection, leave=_seat_left, want=_seat_want, bots="join")
    _seating = cast
    on_frame(lambda event: cast.frame(event.time_seconds))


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
        respawn = None if _unseated is None else _unseated.respawn
        _seated[self.slot] = (held.generation, Want(hero=hero, team=team, respawn=respawn))
        _start_seating()
        return True


def set_respawn_delay(seconds: float | None) -> None:
    """set_respawn_delay brings every fallen hero back after seconds, in
    place of the game's own respawn time. None leaves fallen heroes to the
    game again."""
    global _unseated
    _unseated = Want(hero="free") if seconds is None else Want(hero="free", respawn=seconds)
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
    _warn_late("on_spawn", _asked is not None and _RESPAWNED in (_asked.modifier_events or ()))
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


def _start(event: StartEvent) -> StartResult:
    # Watch the game's own event when the mod hears spawns.
    global _asked
    _tell_start(event)
    result = _wanted()
    if _spawns and _RESPAWNED not in _modifier_event_handlers:
        result.modifier_events.append(_RESPAWNED)
    _asked = result
    return result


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
    _tell_frame(event)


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
    after(0, lambda: _tell_chat(event))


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


def _modifier_fired(event: ModifierFiredEvent) -> None:
    if event.name == _RESPAWNED and _spawns:
        _respawned(event.player)
    _tell_modifier_event(event)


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


# _LIBRARY works around the events the library has a part in.
_LIBRARY: dict[str, Callable[[Any], Any]] = {
    "start": _start,
    "frame": _frame,
    "command": _command,
    "chat": _chat,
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
    "modifier_fired": _modifier_fired,
    "restored": _tell_restored,
    "players_changed": _players_changed,
    # A join and a leave run at once, so the leaving player's hero still reads.
    "player_joined": _tell_player_join,
    "player_away": _tell_player_away,
    "player_returned": _tell_player_return,
    "player_left": _tell_player_leave,
}

# _HANDLERS delivers each event to the library and the mod.
_HANDLERS = _mod_handlers(_LIBRARY)

_modlock.handle(lambda data: _serve_mod(_HANDLERS, data))
