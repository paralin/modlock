---- MODULE StepModel ----
\* A mod's step movement, as step_model.cc runs it. The mod hands a player's
\* hero to its step module with a state block, takes it back, or replaces the
\* block; the game runs each player's commands in order, through the module
\* for a running player and by its own movement otherwise; the mod reads a
\* running player's block and the command it follows. A step may fail, which
\* hands the hero back to the game's own movement and logs once. Players the
\* module moves and players the game moves share one game. A player who
\* leaves frees the slot, and the next player there starts with new command
\* numbers.
\*
\* The rule checked: a running player's block is the module's state after
\* exactly the command StepState names, folded from the block the mod last
\* handed over, so a player's game may restore it for that command; the
\* module stops moving a hero once its step fails; each failure logs once; a player who
\* arrives in a slot inherits nothing; and the movement handler is held
\* exactly while the module may move someone.
\*
\* Ghost variables: base records the command and block each run started
\* from, so the invariants can recompute a run; fresh marks a slot whose new
\* player the mod has not handed over yet. Neither exists in the code.
\*
\* Left out: what the step computes (any deterministic function of the block
\* and the command), the motion, which the engine replicates, and the module
\* load, whose failure makes StepMovement fail before any state changes.
EXTENDS Naturals, FiniteSets

CONSTANTS Players, MaxCmd, K

Blocks == 0..(K - 1)
NoCmd == MaxCmd + 1
Modes == {"native", "running", "failed"}

\* Step is the module: deterministic in the block and the command.
Step(s, c) == (s + c + 1) % K

\* Fold is the block after commands from+1..to, starting from s.
RECURSIVE Fold(_, _, _)
Fold(s, from, to) == IF from >= to THEN s ELSE Step(Fold(s, from, to - 1), to)

VARIABLES mode, block, cmd, next, held, fails, logs, base, moved, fresh
vars == <<mode, block, cmd, next, held, fails, logs, base, moved, fresh>>

TypeOK ==
  /\ mode \in [Players -> Modes]
  /\ block \in [Players -> Blocks]
  /\ cmd \in [Players -> 0..MaxCmd \cup {NoCmd}]
  /\ next \in [Players -> 0..MaxCmd]
  /\ held \in BOOLEAN
  /\ fails \in [Players -> Nat]
  /\ logs \in [Players -> Nat]
  /\ base \in [Players -> [from: 0..MaxCmd, start: Blocks]]
  /\ moved \in [Players -> {"module", "native", "none"}]
  /\ fresh \in [Players -> BOOLEAN]

Init ==
  /\ mode = [p \in Players |-> "native"]
  /\ block = [p \in Players |-> 0]
  /\ cmd = [p \in Players |-> NoCmd]
  /\ next = [p \in Players |-> 0]
  /\ held = FALSE
  /\ fails = [p \in Players |-> 0]
  /\ logs = [p \in Players |-> 0]
  /\ base = [p \in Players |-> [from |-> 0, start |-> 0]]
  /\ moved = [p \in Players |-> "none"]
  /\ fresh = [p \in Players |-> TRUE]

\* Hold keeps the movement handler installed while some player is not
\* native, a failed one included.
Hold(m) == held' = (\E q \in Players : m[q] # "native")

\* StepMovement with a block: start, or restart, the player from it. Their
\* next command steps from the block.
Start(p, s) ==
  /\ mode' = [mode EXCEPT ![p] = "running"]
  /\ block' = [block EXCEPT ![p] = s]
  /\ cmd' = [cmd EXCEPT ![p] = NoCmd]
  /\ base' = [base EXCEPT ![p] = [from |-> next[p], start |-> s]]
  /\ fresh' = [fresh EXCEPT ![p] = FALSE]
  /\ Hold(mode')
  /\ UNCHANGED <<next, fails, logs, moved>>

\* StepMovement without a block: the game's own movement takes the hero.
Stop(p) ==
  /\ mode' = [mode EXCEPT ![p] = "native"]
  /\ Hold(mode')
  /\ UNCHANGED <<block, cmd, next, fails, logs, base, moved, fresh>>

\* The game runs the player's next command. A running player's module steps
\* it, or fails, which hands the hero back and logs once.
Run(p) ==
  /\ next[p] < MaxCmd
  /\ LET c == next[p] + 1 IN
     /\ next' = [next EXCEPT ![p] = c]
     /\ IF mode[p] = "running"
          THEN \/ /\ block' = [block EXCEPT ![p] = Step(block[p], c)]
                  /\ cmd' = [cmd EXCEPT ![p] = c]
                  /\ moved' = [moved EXCEPT ![p] = "module"]
                  /\ UNCHANGED <<mode, held, fails, logs>>
               \/ /\ mode' = [mode EXCEPT ![p] = "failed"]
                  /\ fails' = [fails EXCEPT ![p] = @ + 1]
                  /\ logs' = [logs EXCEPT ![p] = @ + 1]
                  /\ moved' = [moved EXCEPT ![p] = "native"]
                  /\ UNCHANGED <<block, cmd, held>>
          ELSE /\ moved' = [moved EXCEPT ![p] = "native"]
               /\ UNCHANGED <<mode, block, cmd, held, fails, logs>>
  /\ UNCHANGED <<base, fresh>>

\* The player leaves; the slot's next player starts clear, with new command
\* numbers.
Leave(p) ==
  /\ mode' = [mode EXCEPT ![p] = "native"]
  /\ block' = [block EXCEPT ![p] = 0]
  /\ cmd' = [cmd EXCEPT ![p] = NoCmd]
  /\ next' = [next EXCEPT ![p] = 0]
  /\ base' = [base EXCEPT ![p] = [from |-> 0, start |-> 0]]
  /\ moved' = [moved EXCEPT ![p] = "none"]
  /\ fresh' = [fresh EXCEPT ![p] = TRUE]
  /\ fails' = [fails EXCEPT ![p] = 0]
  /\ logs' = [logs EXCEPT ![p] = 0]
  /\ Hold(mode')

\* The mod stops or the world ends: every hero goes back to the game.
Clear ==
  /\ mode' = [p \in Players |-> "native"]
  /\ held' = FALSE
  /\ UNCHANGED <<block, cmd, next, fails, logs, base, moved, fresh>>

Next ==
  \/ \E p \in Players, s \in Blocks : Start(p, s)
  \/ \E p \in Players : Stop(p) \/ Run(p) \/ Leave(p)
  \/ Clear

Spec == Init /\ [][Next]_vars

\* A running player's block is its run's fold through its last command.
RunMatches ==
  \A p \in Players :
    mode[p] = "running" =>
      block[p] = IF cmd[p] = NoCmd THEN base[p].start
                 ELSE Fold(base[p].start, base[p].from, cmd[p])

\* A failed step, and every command of the hero after it, moves natively.
FailedMovesNative ==
  \A p \in Players : mode[p] = "failed" => moved[p] = "native"

\* Each failure logs once.
LogsOnce == \A p \in Players : logs[p] = fails[p]

\* A slot's new player inherits no run.
LeaveClears == \A p \in Players : fresh[p] => mode[p] = "native"

\* The handler is held exactly while some hero is not native.
HeldMatches == held = (\E p \in Players : mode[p] # "native")
====
