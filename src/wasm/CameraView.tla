---- MODULE CameraView ----
\* What one player sees from, as the Camera module owns it. The views are
\* the player's hero, the spectators, watching a hero (in its eye or chasing
\* it), the roaming free camera, and an entity camera: a point_camera the
\* client renders through while the player keeps their living hero.
\*
\* An entity camera is three resources the module creates together and
\* removes together: the camera entities (intro_camera and, for an instant
\* cut, pre_intro_camera), the player hold on the stock camera-override
\* modifier, and the visibility origin the view-origin hook reports, which
\* moves the engine's visibility test from the hero to the camera. The
\* origin is not stored: the hook derives it from the open camera, so it is
\* a definition here.
\*
\* Every camera call leaves the view it finds. A call that fails part way
\* leaves the view, and every resource, as it was. The mod stopping (Clear)
\* and the player leaving return everything. The mod, or the world, can
\* remove a camera entity behind the module's back; the next frame closes
\* the camera.
EXTENDS Naturals

Views == {"hero", "spectate", "watch", "free", "entity"}
Lives == {"alive", "dead", "none"}

VARIABLES view, life, cameras, hold, lost, running, opens
vars == <<view, life, cameras, hold, lost, running, opens>>

\* Origin is where the hook asks the engine to test visibility from.
Origin == IF view = "entity" /\ cameras > 0 THEN "camera" ELSE "pawn"

\* MaxOpens bounds the opens the checker explores.
MaxOpens == 3

Init == /\ view = "hero" /\ life = "alive" /\ cameras = 0 /\ hold = FALSE
        /\ lost = FALSE /\ running = TRUE /\ opens = 0

\* Close removes an open entity camera's entities and releases its hold.
Closed(v) == IF v = "entity" THEN <<0, FALSE>> ELSE <<cameras, hold>>
CloseThen(next) == /\ cameras' = Closed(view)[1] /\ hold' = Closed(view)[2]
                   /\ lost' = FALSE /\ view' = next

\* Spectate moves the player to the spectators, without a hero.
Spectate == /\ running /\ CloseThen("spectate") /\ life' = "none"
            /\ UNCHANGED <<running, opens>>

\* Watch follows a hero; the player's own hero is dead or gone.
Watch == /\ running /\ life # "alive" /\ CloseThen("watch")
         /\ UNCHANGED <<life, running, opens>>

\* FreeCamera roams from a pose, leaving a living hero where it stands.
Free == /\ running /\ CloseThen("free") /\ UNCHANGED <<life, running, opens>>

\* Unwatch returns the player to their hero from any view.
Unwatch == /\ running /\ CloseThen("hero") /\ UNCHANGED <<life, running, opens>>

\* Open needs a living hero, since the override modifier sits on it. Over an
\* open camera it moves that camera; from watching or roaming it returns the
\* player to their hero first; otherwise it creates the entities and takes
\* the hold.
Open == /\ running /\ life = "alive" /\ opens < MaxOpens
        /\ opens' = opens + 1 /\ view' = "entity" /\ lost' = FALSE
        /\ IF view = "entity" /\ ~lost
              THEN UNCHANGED <<cameras, hold>>
              ELSE /\ cameras' = 2 /\ hold' = TRUE
        /\ UNCHANGED <<life, running>>

\* OpenFails: a create, a visibility rule or the hold fails, so the module
\* removes what it made and the view stays.
OpenFails == /\ running /\ life = "alive" /\ view # "entity"
             /\ UNCHANGED vars

\* Move places an open camera; the hook reads the new place next pass.
Move == /\ running /\ view = "entity" /\ ~lost /\ UNCHANGED vars

\* The hero dies and comes back; the player hold keeps the override across
\* the respawn, so an entity camera stays open.
Die == /\ life = "alive" /\ life' = "dead"
       /\ UNCHANGED <<view, cameras, hold, lost, running, opens>>
Respawn == /\ life = "dead" /\ life' = "alive"
           /\ UNCHANGED <<view, cameras, hold, lost, running, opens>>

\* Lost: the mod or the world removes a camera entity.
Lost == /\ cameras > 0 /\ cameras' = cameras - 1 /\ lost' = TRUE
        /\ UNCHANGED <<view, life, hold, running, opens>>

\* Frame closes an entity camera that lost an entity.
Frame == /\ view = "entity" /\ lost /\ CloseThen("hero")
         /\ UNCHANGED <<life, running, opens>>

\* Clear, as the mod stops, returns a watching or roaming player, or one on
\* an entity camera, to their hero. A spectator stays one until a hero
\* selection seats them.
Clear == /\ running /\ running' = FALSE
         /\ CloseThen(IF view = "spectate" THEN "spectate" ELSE "hero")
         /\ UNCHANGED <<life, opens>>

\* Done: the stopped mod makes no more calls.
Done == ~running /\ UNCHANGED vars

\* Leave forgets the player; a joiner in the slot starts at their hero with
\* nothing open.
Leave == /\ running /\ cameras' = 0 /\ hold' = FALSE /\ lost' = FALSE
         /\ view' = "hero" /\ life' = "alive"
         /\ UNCHANGED <<running, opens>>

Next == Spectate \/ Watch \/ Free \/ Unwatch \/ Open \/ OpenFails \/ Move
        \/ Die \/ Respawn \/ Lost \/ Frame \/ Clear \/ Leave \/ Done
Spec == Init /\ [][Next]_vars /\ WF_vars(Frame)

TypeOK == /\ view \in Views /\ life \in Lives /\ cameras \in 0..2
          /\ hold \in BOOLEAN /\ lost \in BOOLEAN /\ running \in BOOLEAN

\* Only an entity camera holds entities, the override or the origin.
NoLeak == view # "entity" => cameras = 0 /\ ~hold /\ Origin = "pawn"

\* An entity camera that lost nothing has its entities, its hold and the
\* camera's origin; opening over it created nothing more.
Whole == view = "entity" /\ ~lost => cameras = 2 /\ hold /\ Origin = "camera"

\* A stopped mod leaves no camera behind.
Stopped == ~running => cameras = 0 /\ ~hold /\ view \in {"hero", "spectate"}

\* A camera that lost an entity closes, or a new open replaces it whole.
LostResolves == lost ~> ~lost
====
