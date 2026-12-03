---- MODULE Controllers ----
\* One player's controller stream, from a mod's watch to the state the mod
\* reads in each frame. The actors, and the code each stands for:
\*
\*   Mod     calls WatchControllers for the player, on and off.
\*   Host    counts each watch as a new epoch and reports the want with it,
\*           applies the frames of the current epoch from the bound stream,
\*           merges presses between mod frames, and marks the stream stale
\*           when its deadline passes with no frame.
\*   Feeder  the host's daemon or game server. It binds a stream to the peer
\*           that carries the player's game and relays the want to that peer.
\*           It keeps no state of its own beyond the binding, so it appears
\*           only in Connect, Lose and DeliverWant.
\*   Client  the player's reader. On a want it starts its reader, which opens
\*           SDL and may block there or fail. It answers each want epoch at
\*           once: with the reader's state while opening or unavailable, and
\*           with the devices' whole state once reading, then changes and
\*           heartbeats. It closes the devices when the want ends or the link
\*           drops, and retries a reader that failed on the next want.
\*   Player  presses and releases a button, and moves the game's focus.
\*   Other   another peer that sends frames for this player.
\*
\* The stream is one reliable ordered stream, so frames are a sequence. Time
\* is abstract: the deadline may fire at any moment, and a frame applied since
\* it last fired rearms it. Opening SDL has no fairness, because an init can
\* block for as long as a permission prompt waits.
EXTENDS Naturals, Sequences
CONSTANTS MaxEpoch, MaxConnects, MaxPresses, MaxInFlight

VARIABLES
  watched, epoch,      \* host: a mod watches the player, and the watch's epoch
  up, connects,        \* the bound peer link, and how many times it connected
  want, wantEpoch,     \* client: the last want the feeder relayed
  reader, sentEpoch,   \* client: the reader's state, and the epoch its last answer carried
  held, focus,         \* player: the button, and whether the game has focus
  unsent, presses,     \* client: presses not sent yet; the player's total presses
  chan,                \* frames in flight on the bound stream
  synced, answer, hHeld, hFocus, recent, stale, \* host: its copy of the stream
  pending, delivered, accepted, from    \* host: presses held, given, applied; whose frames
vars == <<watched, epoch, up, connects, want, wantEpoch, reader, sentEpoch,
          held, focus, unsent, presses, chan, synced, answer, hHeld, hFocus,
          recent, stale, pending, delivered, accepted, from>>

Readers == {"idle", "opening", "reading", "unavailable"}

\* The devices are open while the reader reads.
Open == reader = "reading"

\* The state a mod reads in each frame. Before the client's full set, it is
\* the reader's state the client last answered, or none.
State == IF ~watched THEN "none"
         ELSE IF ~synced THEN answer
         ELSE IF stale THEN "stale"
         ELSE IF ~hFocus THEN "unfocused"
         ELSE "live"

\* The client reports a held button only while the game has focus, so a
\* player who looks away does not leave a stick or trigger held.
Report == held /\ focus

\* The feeder accepts a stream only from the peer that carries the player's
\* game connection.
PeerCarriesGame(p) == p = "owner"

Frame(kind, e, n) ==
  [kind |-> kind, epoch |-> e, held |-> Report, focus |-> focus, presses |-> n]

Init ==
  /\ watched = FALSE /\ epoch = 0
  /\ up = FALSE /\ connects = 0
  /\ want = FALSE /\ wantEpoch = 0
  /\ reader = "idle" /\ sentEpoch = 0
  /\ held = FALSE /\ focus \in BOOLEAN
  /\ unsent = 0 /\ presses = 0
  /\ chan = <<>>
  /\ synced = FALSE /\ answer = "none" /\ hHeld = FALSE /\ hFocus = FALSE
  /\ recent = FALSE /\ stale = FALSE
  /\ pending = 0 /\ delivered = 0 /\ accepted = 0 /\ from = "none"

ClientVars == <<want, wantEpoch, reader, sentEpoch, unsent>>
HostVars == <<synced, answer, hHeld, hFocus, recent, stale, pending, delivered, accepted, from>>
PlayerVars == <<held, focus, presses>>

\* A mod calls WatchControllers: a new epoch, and nothing to show until the
\* client answers it.
Watch ==
  /\ ~watched /\ epoch < MaxEpoch
  /\ watched' = TRUE /\ epoch' = epoch + 1
  /\ UNCHANGED <<up, connects, chan>> /\ UNCHANGED ClientVars
  /\ UNCHANGED PlayerVars /\ UNCHANGED HostVars

\* The mod stops watching, or stops. The host drops its copy and the presses
\* the mod has not taken.
Unwatch ==
  /\ watched
  /\ watched' = FALSE
  /\ synced' = FALSE /\ answer' = "none" /\ hHeld' = FALSE /\ stale' = FALSE
  /\ recent' = FALSE /\ pending' = 0 /\ accepted' = delivered
  /\ UNCHANGED <<epoch, up, connects, chan, hFocus, delivered, from>>
  /\ UNCHANGED ClientVars /\ UNCHANGED PlayerVars

\* The client's peer link comes up and the feeder binds its stream. A new
\* connection starts the client with no want.
Connect ==
  /\ ~up /\ connects < MaxConnects
  /\ up' = TRUE /\ connects' = connects + 1 /\ chan' = <<>>
  /\ want' = FALSE /\ wantEpoch' = 0 /\ sentEpoch' = 0 /\ unsent' = 0
  /\ UNCHANGED <<watched, epoch, reader>> /\ UNCHANGED PlayerVars
  /\ UNCHANGED HostVars

\* The link drops or the client exits: frames in flight are lost, the client
\* closes its devices, and the host's copy goes with the stream, the presses
\* the mod has not taken included, since a stream that shows none lists no
\* device to carry them.
Lose ==
  /\ up
  /\ up' = FALSE /\ chan' = <<>> /\ reader' = "idle" /\ want' = FALSE
  /\ synced' = FALSE /\ answer' = "none" /\ hHeld' = FALSE /\ stale' = FALSE
  /\ recent' = FALSE
  /\ UNCHANGED <<watched, epoch, connects, wantEpoch, sentEpoch, unsent>>
  /\ UNCHANGED PlayerVars
  /\ pending' = 0 /\ accepted' = delivered
  /\ UNCHANGED <<hFocus, delivered, from>>

\* The feeder relays the host's latest want. Wants coalesce, so a watch that
\* ends and starts again before a relay reaches the client as one new epoch.
\* A reader that failed is retried on the next want.
DeliverWant ==
  /\ up /\ <<want, wantEpoch>> # <<watched, epoch>>
  /\ want' = watched /\ wantEpoch' = epoch
  /\ reader' = IF reader = "unavailable" THEN "idle" ELSE reader
  /\ UNCHANGED <<watched, epoch, up, connects, sentEpoch, unsent, chan>>
  /\ UNCHANGED PlayerVars /\ UNCHANGED HostVars

\* On a want, the client starts its reader, which begins opening SDL.
Start ==
  /\ up /\ want /\ reader = "idle"
  /\ reader' = "opening"
  /\ UNCHANGED <<watched, epoch, up, connects, want, wantEpoch, sentEpoch, unsent, chan>>
  /\ UNCHANGED PlayerVars /\ UNCHANGED HostVars

\* SDL opens: the reader reads, and owes the current epoch its full set.
Ready ==
  /\ reader = "opening"
  /\ reader' = "reading" /\ sentEpoch' = 0 /\ unsent' = 0
  /\ UNCHANGED <<watched, epoch, up, connects, want, wantEpoch, chan>>
  /\ UNCHANGED PlayerVars /\ UNCHANGED HostVars

\* SDL fails to load or start: the reader owes the current epoch its reason.
Fail ==
  /\ reader = "opening"
  /\ reader' = "unavailable" /\ sentEpoch' = 0
  /\ UNCHANGED <<watched, epoch, up, connects, want, wantEpoch, unsent, chan>>
  /\ UNCHANGED PlayerVars /\ UNCHANGED HostVars

\* Until it reads, the client answers each want epoch with the reader's
\* state, so a blocked or failed reader does not look like no client.
SendState ==
  /\ up /\ want /\ reader \in {"opening", "unavailable"}
  /\ sentEpoch # wantEpoch /\ Len(chan) < MaxInFlight
  /\ sentEpoch' = wantEpoch
  /\ chan' = Append(chan, Frame(reader, wantEpoch, 0))
  /\ UNCHANGED <<watched, epoch, up, connects, want, wantEpoch, reader, unsent>>
  /\ UNCHANGED PlayerVars /\ UNCHANGED HostVars

\* A reading client answers each want epoch with the devices' whole state.
SendFull ==
  /\ up /\ want /\ Open /\ sentEpoch # wantEpoch /\ Len(chan) < MaxInFlight
  /\ sentEpoch' = wantEpoch /\ unsent' = 0
  /\ chan' = Append(chan, Frame("full", wantEpoch, 0))
  /\ UNCHANGED <<watched, epoch, up, connects, want, wantEpoch, reader>>
  /\ UNCHANGED PlayerVars /\ UNCHANGED HostVars

\* Then a change, or a heartbeat when nothing changed.
SendDelta ==
  /\ up /\ Open /\ want /\ sentEpoch = wantEpoch /\ Len(chan) < MaxInFlight
  /\ chan' = Append(chan, Frame("delta", sentEpoch, unsent)) /\ unsent' = 0
  /\ UNCHANGED <<watched, epoch, up, connects, want, wantEpoch, reader, sentEpoch>>
  /\ UNCHANGED PlayerVars /\ UNCHANGED HostVars

\* With no want, the client closes the devices, or forgets a failed reader.
\* An opening reader closes once SDL returns.
Close ==
  /\ reader \in {"reading", "unavailable"} /\ ~want
  /\ reader' = "idle" /\ sentEpoch' = 0 /\ unsent' = 0
  /\ UNCHANGED <<watched, epoch, up, connects, want, wantEpoch, chan>>
  /\ UNCHANGED PlayerVars /\ UNCHANGED HostVars

Press ==
  /\ ~held /\ presses < MaxPresses
  /\ held' = TRUE /\ presses' = presses + 1
  /\ unsent' = IF Open /\ focus THEN unsent + 1 ELSE unsent
  /\ UNCHANGED <<watched, epoch, up, connects, want, wantEpoch, reader, sentEpoch>>
  /\ UNCHANGED <<focus, chan>> /\ UNCHANGED HostVars

Release ==
  /\ held /\ held' = FALSE
  /\ UNCHANGED <<watched, epoch, up, connects, chan, focus, presses>>
  /\ UNCHANGED ClientVars /\ UNCHANGED HostVars

Refocus ==
  /\ focus' = ~focus
  /\ UNCHANGED <<watched, epoch, up, connects, chan, held, presses>>
  /\ UNCHANGED ClientVars /\ UNCHANGED HostVars

\* The host applies the next frame between server frames. It keeps a frame of
\* the watch's own epoch, a delta only on top of that epoch's full set, and
\* drops the rest. A reader's state replaces the copy, as a full set does.
Receive ==
  /\ Len(chan) > 0
  /\ LET f == Head(chan) IN
     /\ chan' = Tail(chan)
     /\ IF ~watched \/ f.epoch # epoch \/ (f.kind = "delta" /\ ~synced)
        THEN UNCHANGED HostVars
        ELSE IF f.kind \in {"opening", "unavailable"}
        THEN /\ synced' = FALSE /\ answer' = f.kind /\ hHeld' = FALSE
             /\ recent' = FALSE /\ stale' = FALSE
             /\ pending' = 0 /\ accepted' = delivered
             /\ UNCHANGED <<hFocus, delivered, from>>
        ELSE /\ synced' = TRUE /\ answer' = "none"
             /\ hHeld' = f.held /\ hFocus' = f.focus
             /\ pending' = pending + f.presses
             /\ accepted' = accepted + f.presses
             /\ recent' = TRUE /\ stale' = FALSE /\ from' = "owner"
             /\ delivered' = delivered
  /\ UNCHANGED <<watched, epoch, up, connects>> /\ UNCHANGED ClientVars
  /\ UNCHANGED PlayerVars

\* Another peer sends a frame for this player. The feeder refuses its stream.
ReceiveOther ==
  /\ watched /\ synced /\ PeerCarriesGame("other")
  /\ hHeld' = TRUE /\ from' = "other"
  /\ UNCHANGED <<synced, answer, hFocus, recent, stale, pending, delivered, accepted>>
  /\ UNCHANGED <<watched, epoch, up, connects, chan>> /\ UNCHANGED ClientVars
  /\ UNCHANGED PlayerVars

\* The host's deadline timer: a frame since the last firing rearms it, and
\* none marks the stream stale. The copy stays, so a short gap does not cut
\* the throttle. Only a synced stream has a deadline, because an opening or
\* unavailable reader sends nothing more until it changes.
Deadline ==
  /\ watched /\ synced /\ ~stale
  /\ IF recent THEN recent' = FALSE /\ stale' = stale
     ELSE stale' = TRUE /\ recent' = recent
  /\ UNCHANGED <<synced, answer, hHeld, hFocus, pending, delivered, accepted, from>>
  /\ UNCHANGED <<watched, epoch, up, connects, chan>> /\ UNCHANGED ClientVars
  /\ UNCHANGED PlayerVars

\* A server frame gives the mod the presses held since the last one.
ModFrame ==
  /\ pending > 0
  /\ delivered' = delivered + pending /\ pending' = 0
  /\ UNCHANGED <<synced, answer, hHeld, hFocus, recent, stale, accepted, from>>
  /\ UNCHANGED <<watched, epoch, up, connects, chan>> /\ UNCHANGED ClientVars
  /\ UNCHANGED PlayerVars

Next ==
  \/ Watch \/ Unwatch \/ Connect \/ Lose \/ DeliverWant
  \/ Start \/ Ready \/ Fail
  \/ SendState \/ SendFull \/ SendDelta \/ Close
  \/ Press \/ Release \/ Refocus
  \/ Receive \/ ReceiveOther \/ Deadline \/ ModFrame

Spec == Init /\ [][Next]_vars
        /\ WF_vars(DeliverWant) /\ WF_vars(Start) /\ WF_vars(SendState)
        /\ WF_vars(SendFull) /\ WF_vars(SendDelta)
        /\ WF_vars(Close) /\ WF_vars(Receive) /\ WF_vars(ModFrame)

TypeOK == reader \in Readers /\ answer \in {"none", "opening", "unavailable"}

\* A synced copy shows the devices, so it carries no reader state.
OneAnswer == synced => answer = "none"

\* Constraint 2: no other peer's frame reaches the mod.
OwnerOnly == from # "other"

\* An unfocused stream shows nothing held.
UnfocusedIdle == State = "unfocused" => ~hHeld

\* Every press the host applied reaches the mod or waits for its next frame,
\* however many frames arrived between two server frames.
PressesKept == delivered + pending = accepted

\* The devices are open only over a live link.
OpenOnlyLinked == Open => up

\* Constraint 3: once no mod watches, the client closes the devices.
ClosesWithoutWatch == (~watched) ~> (~Open \/ watched)

\* A watched player with a link stops reading as no client, even while SDL
\* blocks: the mod learns whether the reader is opening, unavailable or
\* streaming.
Answers == (watched /\ up) ~> (State # "none" \/ ~watched \/ ~up)

\* Constraint 7: a watched player whose reader reads reaches a live or
\* unfocused stream again, whatever watches ended and began before, unless
\* the reader reopens for a later want and SDL then blocks or fails.
Recovers ==
  (watched /\ up /\ Open) ~>
    (State \in {"live", "unfocused"} \/ ~watched \/ ~up
     \/ reader \in {"opening", "unavailable"})
====
