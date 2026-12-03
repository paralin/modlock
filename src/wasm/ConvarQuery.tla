---- MODULE ConvarQuery ----
\* One player slot's client console variable queries: the mailbox that holds
\* each query from its ask until its owner takes the outcome, the host's hero
\* preselect for a player on the team screen, and one mod's query. A
\* connection generation names each connection the slot holds, and a query
\* belongs to the generation it asked. A reply for an earlier connection
\* reads as left, so no answer reaches the wrong player. Every step runs on
\* the frame thread except a reply, which the mailbox's lock makes atomic.
EXTENDS Naturals
CONSTANTS MaxGen, MaxCookies
Cookies == 1..MaxCookies
Absent == [st |-> "absent", gen |-> 0, value |-> "none"]
NoPreselect == [gen |-> 0, st |-> "none", cookie |-> 0, from |-> 0]
VARIABLES gen, live, screen, held, overrode, from, mailbox, next, pre, mq, mcookie, events, stale
vars == <<gen, live, screen, held, overrode, from, mailbox, next, pre, mq, mcookie, events, stale>>

\* gen and live are the slot's connection. screen is the team screen or the
\* player's side. held is the player's hero: none, picked in the game's
\* picker, or preselected; from is the generation whose answer preselected
\* it, and overrode records a preselect over a hero the player already had.
\* mailbox maps each cookie to its query: absent, waiting, replied or
\* expired, with the generation that asked and the reply's value. pre is the
\* preselect entry, and mq the mod's query, which has had events endings;
\* stale records a mod handed a value its slot's current connection never
\* gave.
Init == /\ gen = 0 /\ live = FALSE /\ screen = "team" /\ held = "none"
        /\ overrode = FALSE /\ from = 0 /\ mailbox = [c \in Cookies |-> Absent]
        /\ next = 1 /\ pre = NoPreselect /\ mq = "idle" /\ mcookie = 0 /\ events = 0
        /\ stale = FALSE

\* Outcome is what ConvarMailbox::Take reads for cookie c: nothing while it
\* waits, left when the slot no longer holds the connection that asked, and
\* timeout for a query that expired or that the mailbox no longer holds.
Outcome(c) == LET q == mailbox[c] IN
              IF q.st = "absent" THEN "timeout"
              ELSE IF ~live \/ q.gen # gen THEN "left"
              ELSE IF q.st = "replied" THEN q.value
              ELSE IF q.st = "expired" THEN "timeout"
              ELSE "waiting"
Forget(m, c) == IF c = 0 THEN m ELSE [m EXCEPT ![c] = Absent]

\* A new connection takes the slot with no hero, on the team screen.
Connect == /\ ~live /\ gen < MaxGen
           /\ gen' = gen + 1 /\ live' = TRUE /\ screen' = "team" /\ held' = "none"
           /\ UNCHANGED <<overrode, from, mailbox, next, pre, mq, mcookie, events, stale>>

\* Seating::Leave drops the slot's preselect and forgets its query; a mod's
\* query stays and reads as left.
Leave == /\ live /\ live' = FALSE /\ pre' = NoPreselect
         /\ mailbox' = IF pre.st = "asked" THEN Forget(mailbox, pre.cookie) ELSE mailbox
         /\ UNCHANGED <<gen, screen, held, overrode, from, next, mq, mcookie, events, stale>>

\* The game's own picker gives the player a hero.
Pick == /\ live /\ held = "none" /\ held' = "picked"
        /\ UNCHANGED <<gen, live, screen, overrode, from, mailbox, next, pre, mq, mcookie, events, stale>>

\* A client reply arrives for a waiting query, or its deadline passes.
Reply(c) == /\ mailbox[c].st = "waiting"
            /\ \E v \in {"hero", "garbled", "refused"} :
                 mailbox' = [mailbox EXCEPT ![c].st = "replied", ![c].value = v]
            /\ UNCHANGED <<gen, live, screen, held, overrode, from, next, pre, mq, mcookie, events, stale>>
Expire(c) == /\ mailbox[c].st = "waiting" /\ mailbox' = [mailbox EXCEPT ![c].st = "expired"]
             /\ UNCHANGED <<gen, live, screen, held, overrode, from, next, pre, mq, mcookie, events, stale>>

\* HeroPreselect::Current starts the entry over for a new generation and
\* forgets the earlier connection's query.
Current == IF pre.gen = gen THEN pre ELSE [NoPreselect EXCEPT !.gen = gen]
CurrentMailbox == IF pre.gen # gen /\ pre.st = "asked" THEN Forget(mailbox, pre.cookie) ELSE mailbox

\* HeroPreselect::Choosing, each frame on the team screen: ask once, or
\* refuse to ask and end, then read the answer.
Ask == /\ live /\ screen = "team" /\ Current.st = "none" /\ next <= MaxCookies
       /\ mailbox' = [CurrentMailbox EXCEPT ![next] = [st |-> "waiting", gen |-> gen, value |-> "none"]]
       /\ pre' = [Current EXCEPT !.st = "asked", !.cookie = next]
       /\ next' = next + 1
       /\ UNCHANGED <<gen, live, screen, held, overrode, from, mq, mcookie, events, stale>>
AskRefused == /\ live /\ screen = "team" /\ Current.st = "none"
              /\ pre' = [Current EXCEPT !.st = "done"] /\ mailbox' = CurrentMailbox
              /\ UNCHANGED <<gen, live, screen, held, overrode, from, next, mq, mcookie, events, stale>>
Read == /\ live /\ screen = "team" /\ pre.gen = gen /\ pre.st = "asked"
        /\ Outcome(pre.cookie) # "waiting"
        /\ mailbox' = Forget(mailbox, pre.cookie)
        /\ pre' = IF Outcome(pre.cookie) = "hero"
                  THEN [pre EXCEPT !.st = "answered", !.from = mailbox[pre.cookie].gen]
                  ELSE [pre EXCEPT !.st = "done"]
        /\ UNCHANGED <<gen, live, screen, held, overrode, from, next, mq, mcookie, events, stale>>

\* Seating::Preselect when the player reaches their side: HeroPreselect::Seated
\* ends the entry, and its hero is selected only for a player with none.
ReachSide == /\ live /\ screen = "team" /\ screen' = "side"
             /\ pre' = [Current EXCEPT !.st = "done"]
             /\ mailbox' = IF Current.st = "asked" THEN Forget(CurrentMailbox, Current.cookie)
                           ELSE CurrentMailbox
             /\ IF Current.st = "answered" /\ held = "none"
                THEN /\ held' = "preselected" /\ from' = Current.from
                     /\ overrode' = (overrode \/ held # "none")
                ELSE UNCHANGED <<held, from, overrode>>
             /\ UNCHANGED <<gen, live, next, mq, mcookie, events, stale>>

\* A mod's query: StartConvarQuery sends it, or refuses it and the library
\* ends it unavailable in the next frame; a frame takes its outcome; the
\* mod stopping drops it with no event.
ModAsk == /\ mq = "idle" /\ live /\ next <= MaxCookies
          /\ mailbox' = [mailbox EXCEPT ![next] = [st |-> "waiting", gen |-> gen, value |-> "none"]]
          /\ mq' = "waiting" /\ mcookie' = next /\ next' = next + 1
          /\ UNCHANGED <<gen, live, screen, held, overrode, from, pre, events, stale>>
ModRefused == /\ mq = "idle" /\ mq' = "ended" /\ events' = events + 1
              /\ UNCHANGED <<gen, live, screen, held, overrode, from, mailbox, next, pre, mcookie, stale>>
ModTake == /\ mq = "waiting" /\ Outcome(mcookie) # "waiting"
           /\ mailbox' = Forget(mailbox, mcookie) /\ mq' = "ended" /\ events' = events + 1
           /\ stale' = (stale \/ (Outcome(mcookie) \in {"hero", "garbled"} /\ mailbox[mcookie].gen # gen))
           /\ UNCHANGED <<gen, live, screen, held, overrode, from, next, pre, mcookie>>
ModStop == /\ mq = "waiting" /\ mailbox' = Forget(mailbox, mcookie) /\ mq' = "dropped"
           /\ UNCHANGED <<gen, live, screen, held, overrode, from, next, pre, mcookie, events, stale>>

Next == \/ Connect \/ Leave \/ Pick \/ Ask \/ AskRefused \/ Read \/ ReachSide
        \/ \E c \in Cookies : Reply(c) \/ Expire(c)
        \/ ModAsk \/ ModRefused \/ ModTake \/ ModStop
Spec == Init /\ [][Next]_vars

\* A preselected hero comes from the answer of the connection that holds it.
OwnAnswer == held = "preselected" => from = gen
\* A preselect never replaces a hero the player already has.
NoOverride == ~overrode
\* A mod hears only a value its player's current connection gave.
NoStaleValue == ~stale
\* A mod's query ends at most once.
EndsOnce == events <= 1
\* Every query the mailbox holds belongs to a preselect or a mod query that
\* still waits for it, so forgotten queries do not fill the mailbox.
NoOrphan == \A c \in Cookies : mailbox[c].st \in {"waiting", "replied"} =>
              \/ pre.st = "asked" /\ pre.cookie = c
              \/ mq = "waiting" /\ mcookie = c
====
