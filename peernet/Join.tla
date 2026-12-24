---- MODULE Join ----
\* join.go awaitLink: a joiner's wait for the game link to the host. The step
\* shown is derived from the admission and the host's presence at signaling:
\* signing in (1) until this PC is admitted, finding the host (2) until the
\* host's PC is present, then connecting (3) until the link opens. A deadline
\* of D ticks without progress ends the wait with the cause of the step it
\* ended in; only a step higher than any before restarts it, so a host that
\* comes and goes cannot hold the join open. A sign-out or refused sign-in
\* ends the wait at once, and names the sign-in as the cause even when the
\* deadline passes before the admission acts on it. The caller may cancel.
\* The dial runs beside the steps: the transport decides when a link opens,
\* so the join takes whatever the dial returns, a link or an error, whatever
\* step it shows. The environment admits, drops, signs out, signs in, moves
\* the host and ends the dial freely while the join waits.
EXTENDS Naturals
CONSTANT D
VARIABLES admitted, usable, present, dialed, phase, shown, best, left, cause
vars == <<admitted, usable, present, dialed, phase, shown, best, left, cause>>
env == <<admitted, usable, present, dialed>>

Step == IF ~admitted THEN 1 ELSE IF ~present THEN 2 ELSE 3
CauseOf(step) == CASE step = 1 -> "service" [] step = 2 -> "host" [] OTHER -> "route"

Init == /\ admitted = FALSE /\ usable \in BOOLEAN /\ present \in BOOLEAN /\ dialed = "pending"
        /\ phase = "waiting" /\ shown = 0 /\ best = 0 /\ left = D /\ cause = "none"

\* The environment changes only while the join waits.
Waiting == phase = "waiting"
Admit == Waiting /\ usable /\ ~admitted /\ admitted' = TRUE /\ UNCHANGED <<usable, present, dialed>>
Drop == Waiting /\ admitted /\ admitted' = FALSE /\ UNCHANGED <<usable, present, dialed>>
SignOut == Waiting /\ usable /\ usable' = FALSE /\ admitted' = FALSE /\ UNCHANGED <<present, dialed>>
SignIn == Waiting /\ ~usable /\ usable' = TRUE /\ UNCHANGED <<admitted, present, dialed>>
Host == Waiting /\ present' = ~present /\ UNCHANGED <<admitted, usable, dialed>>
Dial == Waiting /\ dialed = "pending" /\ dialed' \in {"linked", "error"}
        /\ UNCHANGED <<admitted, usable, present>>
Env == (Admit \/ Drop \/ SignOut \/ SignIn \/ Host \/ Dial)
       /\ UNCHANGED <<phase, shown, best, left, cause>>

\* The joiner reports each change of step, restarting the deadline only at a
\* new highest step.
Report == /\ Waiting /\ shown # Step
          /\ shown' = Step
          /\ best' = IF Step > best THEN Step ELSE best
          /\ left' = IF Step > best THEN D ELSE left
          /\ UNCHANGED <<env, phase, cause>>
Tick == /\ Waiting /\ best > 0 /\ left > 0 /\ left' = left - 1
        /\ UNCHANGED <<env, phase, shown, best, cause>>
Expire == /\ Waiting /\ best > 0 /\ left = 0
          /\ phase' = "failed" /\ cause' = IF usable THEN CauseOf(Step) ELSE "signin"
          /\ UNCHANGED <<env, shown, best, left>>
SignedOut == /\ Waiting /\ ~usable /\ ~admitted
             /\ phase' = "failed" /\ cause' = "signin"
             /\ UNCHANGED <<env, shown, best, left>>
Link == /\ Waiting /\ dialed = "linked" /\ phase' = "linked"
        /\ UNCHANGED <<env, shown, best, left, cause>>
DialFailed == /\ Waiting /\ dialed = "error"
              /\ phase' = "failed" /\ cause' = "dial"
              /\ UNCHANGED <<env, shown, best, left>>
Cancel == Waiting /\ phase' = "cancelled" /\ UNCHANGED <<env, shown, best, left, cause>>

Next == Env \/ Report \/ Tick \/ Expire \/ SignedOut \/ Link \/ DialFailed \/ Cancel \/ UNCHANGED vars
Spec == Init /\ [][Next]_vars
FairSpec == Spec /\ WF_vars(Report) /\ WF_vars(Tick) /\ WF_vars(Expire) /\ WF_vars(SignedOut)
            /\ WF_vars(Link) /\ WF_vars(DialFailed)

TypeOK == /\ phase \in {"waiting", "linked", "failed", "cancelled"}
          /\ shown \in 0..3 /\ best \in 0..3 /\ left \in 0..D
          /\ dialed \in {"pending", "linked", "error"}
          /\ cause \in {"none", "signin", "dial", "service", "host", "route"}
\* A failed join names a cause, and a deadline names the step it ended in.
FailureNamesCause == phase = "failed" => cause # "none"
CauseIsCurrent == phase = "failed" /\ cause \notin {"signin", "dial"} => cause = CauseOf(Step)
\* A join that ends without a usable sign-in names the sign-in, unless its
\* dial failed first, whose error it reports as it is.
SignOutNamed == phase = "failed" /\ ~usable => cause \in {"signin", "dial"}
\* The deadline restarts at most once per step, so progress is monotone.
BestMonotone == [][best' >= best]_vars
\* No join waits forever, whatever the host and the sign-in do.
Ends == <>(phase # "waiting")
====
