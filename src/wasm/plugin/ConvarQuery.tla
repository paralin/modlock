---- MODULE ConvarQuery ----
\* One player slot's client console variable queries: the mailbox that holds
\* each query from its ask until its owner takes the outcome, and one mod's
\* query. A connection generation names each connection the slot holds, and
\* a query belongs to the generation it asked. A reply for an earlier
\* connection reads as left, so no answer reaches the wrong player. Every
\* step runs on the frame thread except a reply, which the mailbox's lock
\* makes atomic.
EXTENDS Naturals
CONSTANTS MaxGen, MaxCookies
Cookies == 1..MaxCookies
Absent == [st |-> "absent", gen |-> 0, value |-> "none"]
VARIABLES gen, live, mailbox, next, mq, mcookie, events, stale
vars == <<gen, live, mailbox, next, mq, mcookie, events, stale>>

\* gen and live are the slot's connection. mailbox maps each cookie to its
\* query: absent, waiting, replied or expired, with the generation that asked
\* and the reply's value. mq is the mod's query, which has had events
\* endings; stale records a mod handed a value its slot's current connection
\* never gave.
Init == /\ gen = 0 /\ live = FALSE /\ mailbox = [c \in Cookies |-> Absent]
        /\ next = 1 /\ mq = "idle" /\ mcookie = 0 /\ events = 0 /\ stale = FALSE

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

\* A new connection takes the slot; the old one leaves. A mod's query stays
\* across a leave and reads as left.
Connect == /\ ~live /\ gen < MaxGen /\ gen' = gen + 1 /\ live' = TRUE
           /\ UNCHANGED <<mailbox, next, mq, mcookie, events, stale>>
Leave == /\ live /\ live' = FALSE
         /\ UNCHANGED <<gen, mailbox, next, mq, mcookie, events, stale>>

\* A client reply arrives for a waiting query, or its deadline passes. The
\* deadline stops while the client is silent, which changes only when Expire
\* fires, so the model lets it fire at any step.
Reply(c) == /\ mailbox[c].st = "waiting"
            /\ \E v \in {"value", "refused"} :
                 mailbox' = [mailbox EXCEPT ![c].st = "replied", ![c].value = v]
            /\ UNCHANGED <<gen, live, next, mq, mcookie, events, stale>>
Expire(c) == /\ mailbox[c].st = "waiting" /\ mailbox' = [mailbox EXCEPT ![c].st = "expired"]
             /\ UNCHANGED <<gen, live, next, mq, mcookie, events, stale>>

\* A mod's query: StartConvarQuery sends it, or refuses it and the library
\* ends it unavailable in the next frame; a frame takes its outcome; the
\* mod stopping drops it with no event.
ModAsk == /\ mq = "idle" /\ live /\ next <= MaxCookies
          /\ mailbox' = [mailbox EXCEPT ![next] = [st |-> "waiting", gen |-> gen, value |-> "none"]]
          /\ mq' = "waiting" /\ mcookie' = next /\ next' = next + 1
          /\ UNCHANGED <<gen, live, events, stale>>
ModRefused == /\ mq = "idle" /\ mq' = "ended" /\ events' = events + 1
              /\ UNCHANGED <<gen, live, mailbox, next, mcookie, stale>>
ModTake == /\ mq = "waiting" /\ Outcome(mcookie) # "waiting"
           /\ mailbox' = Forget(mailbox, mcookie) /\ mq' = "ended" /\ events' = events + 1
           /\ stale' = (stale \/ (Outcome(mcookie) = "value" /\ mailbox[mcookie].gen # gen))
           /\ UNCHANGED <<gen, live, next, mcookie>>
ModStop == /\ mq = "waiting" /\ mailbox' = Forget(mailbox, mcookie) /\ mq' = "dropped"
           /\ UNCHANGED <<gen, live, next, mcookie, events, stale>>

Next == \/ Connect \/ Leave
        \/ \E c \in Cookies : Reply(c) \/ Expire(c)
        \/ ModAsk \/ ModRefused \/ ModTake \/ ModStop
Spec == Init /\ [][Next]_vars

\* A mod hears only a value its player's current connection gave.
NoStaleValue == ~stale
\* A mod's query ends at most once.
EndsOnce == events <= 1
\* Every query the mailbox holds belongs to a mod query that still waits for
\* it, so forgotten queries do not fill the mailbox.
NoOrphan == \A c \in Cookies : mailbox[c].st \in {"waiting", "replied"} =>
              mq = "waiting" /\ mcookie = c
====
