---- MODULE Session ----
\* A play session, as session.go runs it: Start mounts the mods' interfaces and
\* content, starts the host and serves the control link; the first Ready event
\* launches the Deadlock client; Stop, which an ended Start context also calls,
\* unmounts, releases the players and then ends the host; and Wait waits for the
\* host, closes the link and the interfaces, and waits for the link's last
\* events.
\*
\* Each goroutine's step is one action: the link's reader (Connect, Handle,
\* LinkEnds), Stop's steps, and Wait's. Not modeled: reloads, which queue until
\* the host connects; the screen server; and Proton.

EXTENDS Naturals

CONSTANT
  LinkEndsWithContext  \* a broken link that closes when Start's context ends

VARIABLES
  host,      \* "starting", "up" once it dials the link, "dead" once it exits
  link,      \* "waiting" for the host, "connected", or "closed"
  event,     \* a Ready event is on the link and not yet handled
  ready,     \* the host sent Ready
  mounted,   \* the mods' package is mounted in the player's game
  once,      \* Served.Stop has run; it runs once
  unmounts,  \* how many times the package was unmounted
  launched,  \* set when the client launched or may no longer launch
  client,    \* the Deadlock client was launched
  ctx,       \* Start's context ended
  pending,   \* ctx's AfterFunc fired and its Stop has not begun
  asked,     \* Stop asked the host to release its players, and it answered or
             \* the wait ran out
  stopPc,    \* Stop's step: "idle", "unmount", "release", "kill", "done"
  waitPc,    \* Wait's step: "host", "close", "drain", "done"
  killedMounted,      \* Stop ended the host while the package was mounted
  killedUnreleased,   \* Stop ended a connected host it never asked to release
  launchedAfterStop   \* the client launched after Stop began

package == <<mounted, once, unmounts>>
history == <<killedMounted, killedUnreleased, launchedAfterStop>>
vars == <<host, link, event, ready, package, launched, client, ctx, pending,
          asked, stopPc, waitPc, history>>

Stopped == stopPc # "idle"

Init ==
  /\ host = "starting" /\ link = "waiting" /\ event = FALSE /\ ready = FALSE
  /\ mounted = TRUE /\ once = FALSE /\ unmounts = 0
  /\ launched = FALSE /\ client = FALSE /\ ctx = FALSE /\ pending = FALSE
  /\ asked = FALSE /\ stopPc = "idle" /\ waitPc = "host"
  /\ killedMounted = FALSE /\ killedUnreleased = FALSE
  /\ launchedAfterStop = FALSE

\* Served.Stop, which runs once.
Unmount ==
  IF once THEN UNCHANGED package
  ELSE mounted' = FALSE /\ once' = TRUE /\ unmounts' = unmounts + 1

\* The host dials the control link and Run accepts it.
Connect ==
  /\ host = "starting" /\ link = "waiting"
  /\ host' = "up" /\ link' = "connected"
  /\ UNCHANGED <<event, ready, package, launched, client, ctx, pending, asked,
                 stopPc, waitPc, history>>

HostReady ==
  /\ host = "up" /\ link = "connected" /\ ~ready
  /\ ready' = TRUE /\ event' = TRUE
  /\ UNCHANGED <<host, link, package, launched, client, ctx, pending, asked,
                 stopPc, waitPc, history>>

\* handle: the first Ready launches the client, unless ctx ended or Stop began.
Handle ==
  /\ event /\ link = "connected"
  /\ event' = FALSE
  /\ launched' = TRUE
  /\ client' = (client \/ (~launched /\ ~ctx))
  /\ launchedAfterStop' = (launchedAfterStop \/ (~launched /\ ~ctx /\ Stopped))
  /\ UNCHANGED <<host, link, ready, package, ctx, pending, asked, stopPc,
                 waitPc, killedMounted, killedUnreleased>>

\* The host exits on its own, or crashes.
Exit ==
  /\ host # "dead"
  /\ host' = "dead"
  /\ UNCHANGED <<link, event, ready, package, launched, client, ctx, pending,
                 asked, stopPc, waitPc, history>>

\* Run reads the end of the connection once the host is gone.
LinkEnds ==
  /\ host = "dead" /\ link = "connected" /\ ~event
  /\ link' = "closed"
  /\ UNCHANGED <<host, event, ready, package, launched, client, ctx, pending,
                 asked, stopPc, waitPc, history>>

\* The broken link: it closes once ctx ends, so Stop has nobody to ask.
LinkCanceled ==
  /\ LinkEndsWithContext
  /\ ctx /\ link # "closed"
  /\ link' = "closed" /\ event' = FALSE
  /\ UNCHANGED <<host, ready, package, launched, client, ctx, pending, asked,
                 stopPc, waitPc, history>>

\* Start's context ends. Until Wait stops it, its AfterFunc calls Stop.
Cancel ==
  /\ ~ctx
  /\ ctx' = TRUE
  /\ pending' = (waitPc = "host")
  /\ UNCHANGED <<host, link, event, ready, package, launched, client, asked,
                 stopPc, waitPc, history>>

\* Stop begins, called directly, as when the player ends the session, or by
\* ctx's AfterFunc. It first sets launched, so no later Ready launches the
\* client.
StopBegin ==
  /\ ~Stopped
  /\ stopPc' = "unmount" /\ pending' = FALSE /\ launched' = TRUE
  /\ UNCHANGED <<host, link, event, ready, package, client, ctx, asked,
                 waitPc, history>>

StopPending == pending /\ StopBegin

StopUnmount ==
  /\ stopPc = "unmount"
  /\ Unmount
  /\ stopPc' = "release"
  /\ UNCHANGED <<host, link, event, ready, launched, client, ctx, pending,
                 asked, waitPc, history>>

\* Stop closes the listener. A host that never connected can no longer do so,
\* and has no players. Otherwise Stop asks the host to release its players, and
\* the host answers or the time runs out.
StopRelease ==
  /\ stopPc = "release"
  /\ stopPc' = "kill"
  /\ asked' = (link = "connected")
  /\ link' = IF link = "waiting" THEN "closed" ELSE link
  /\ UNCHANGED <<host, event, ready, package, launched, client, ctx, pending,
                 waitPc, history>>

StopKill ==
  /\ stopPc = "kill"
  /\ host' = "dead" /\ stopPc' = "done"
  /\ killedMounted' = (killedMounted \/ mounted)
  /\ killedUnreleased' = (killedUnreleased \/ (host = "up" /\ ~asked))
  /\ UNCHANGED <<link, event, ready, package, launched, client, ctx, pending,
                 asked, waitPc, launchedAfterStop>>

\* Wait: once the host exits, stop ctx's AfterFunc and close the listener.
WaitHost ==
  /\ waitPc = "host" /\ host = "dead"
  /\ waitPc' = "close"
  /\ link' = IF link = "waiting" THEN "closed" ELSE link
  /\ UNCHANGED <<host, event, ready, package, launched, client, ctx, pending,
                 asked, stopPc, history>>

\* Then close the interfaces.
WaitClose ==
  /\ waitPc = "close"
  /\ Unmount
  /\ waitPc' = "drain"
  /\ UNCHANGED <<host, link, event, ready, launched, client, ctx, pending,
                 asked, stopPc, history>>

\* Then wait for Run to return.
WaitDrain ==
  /\ waitPc = "drain" /\ link = "closed"
  /\ waitPc' = "done"
  /\ UNCHANGED <<host, link, event, ready, package, launched, client, ctx,
                 pending, asked, stopPc, history>>

Done == waitPc = "done" /\ UNCHANGED vars

Progress ==
  \/ Handle \/ LinkEnds \/ LinkCanceled \/ StopPending \/ StopUnmount
  \/ StopRelease \/ StopKill \/ WaitHost \/ WaitClose \/ WaitDrain
Next == Progress \/ Connect \/ HostReady \/ Exit \/ Cancel \/ StopBegin \/ Done
Spec == Init /\ [][Next]_vars /\ WF_vars(Progress)

\* The package is unmounted at most once, so a second unmount never removes a
\* block a later session wrote.
UnmountOnce == unmounts <= 1
\* Stop unmounts before it ends the host, since the game holds gameinfo.gi
\* once its server stops.
UnmountBeforeKill == ~killedMounted
\* Stop ends a connected host only after the host released its players or the
\* wait for it ran out, since a player keeps the console variables the server
\* changed until the server restores them.
ReleaseBeforeKill == ~killedUnreleased
\* The client starts only after the server is ready, and never once Stop has
\* begun.
LaunchAfterReady == client => ready
NoLaunchAfterStop == ~launchedAfterStop
\* A stopped session, or one whose host exits, reaches the end of Wait with
\* the package unmounted.
Ends == (Stopped \/ host = "dead") ~> (waitPc = "done" /\ ~mounted)
====
