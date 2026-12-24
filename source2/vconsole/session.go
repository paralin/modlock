package vconsole

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pkg/errors"
)

// Session is a client that leaves the game's settings as it found them. The
// game saves some variables to the player's configuration when it exits, so a
// Session records the value of each variable before it first changes it, and
// Restore sets them back. Its methods may be called from any goroutine; those
// that run commands take turns.
type Session struct {
	// client is the connection.
	client *Client
	// turn holds a value while a step of several commands runs.
	turn chan struct{}

	// mu guards the fields below.
	mu sync.Mutex
	// changed holds the variables this session changed and has not restored,
	// in the order it first changed them.
	changed []Set
	// introGone is set once the hideout's intro was removed. The game plays it
	// once.
	introGone bool
}

// NewSession returns a session over client, which it closes.
func NewSession(client *Client) *Session {
	return &Session{client: client, turn: make(chan struct{}, 1)}
}

// Client returns the session's connection, to read the log and the variables.
// Change nothing through it, since the session would not restore it.
func (s *Session) Client() *Client { return s.client }

// Close ends the connection without restoring anything. The game keeps
// running.
func (s *Session) Close() error { return s.client.Close() }

// take waits for a turn and returns the function that ends it.
func (s *Session) take(ctx context.Context) (func(), error) { return s.client.take(ctx, s.turn) }

// Mismatch is a variable that did not take the value a command gave it, such
// as one out of range.
type Mismatch struct {
	// Name is the variable's name.
	Name string
	// Asked is the value the command gave.
	Asked string
	// Value is the value the game holds.
	Value string
}

// Result is what Run's commands did.
type Result struct {
	Output
	// Unknown names the commands the game does not have. The game says
	// nothing about one it hides.
	Unknown []string
	// Mismatches are the variables that hold another value than asked.
	Mismatches []Mismatch
}

// Run runs console text that passes Guard and collects its output. It records
// each listed variable the text sets before running it, and reads it back
// after.
func (s *Session) Run(ctx context.Context, commands string, how Execution) (*Result, error) {
	// Refuse what would strand the session.
	if strings.TrimSpace(commands) == "" {
		return nil, errors.New("name a console command to run")
	}
	if err := checkCommands(commands); err != nil {
		return nil, err
	}
	if err := Guard(commands); err != nil {
		return nil, err
	}
	end, err := s.take(ctx)
	if err != nil {
		return nil, err
	}
	defer end()

	// Record what the text changes, then run it.
	asked := changes(commands, s.client.ConVar)
	names := make([]string, len(asked))
	for i, change := range asked {
		names[i] = change.name
	}
	if err := s.record(ctx, names); err != nil {
		return nil, err
	}
	output, err := s.client.Execute(ctx, commands, how)
	if err != nil {
		return nil, err
	}

	// Read the variables back, unless the game stopped running commands.
	result := &Result{Output: *output}
	result.Lines, result.Unknown = setApart(output.Lines)
	if !output.Completed || len(names) == 0 {
		return result, nil
	}
	values, err := s.readBack(ctx, names)
	if err != nil {
		return nil, err
	}
	for _, change := range asked {
		if value, ok := values[key(change.name)]; ok && change.known && !sameValue(change.value, value) {
			result.Mismatches = append(result.Mismatches, Mismatch{Name: change.name, Asked: change.value, Value: value})
		}
	}
	return result, nil
}

// setApart returns lines without the game's complaints about commands it does
// not have, and the names of those commands.
func setApart(lines []Line) (rest []Line, unknown []string) {
	named := make(map[string]bool)
	for _, line := range lines {
		name, complaint := unknownCommand(line.Text)
		switch {
		case !complaint:
			rest = append(rest, line)
		case !named[name]:
			named[name] = true
			unknown = append(unknown, name)
		}
	}
	return rest, unknown
}

// Get returns the values of variables by the name given. One the game did not
// list is left out.
func (s *Session) Get(ctx context.Context, names ...string) (map[string]string, error) {
	// Ask only for listed variables, since a bare name runs a command.
	names = slices.DeleteFunc(slices.Clone(names), func(name string) bool {
		listed, ok := s.client.ConVar(name)
		return !ok || listed.Command
	})
	if len(names) == 0 {
		return nil, nil
	}

	// Ask for them all at once.
	end, err := s.take(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	values, err := s.query(ctx, names)
	if err != nil {
		return nil, err
	}
	return byName(names, values), nil
}

// byName returns values, which are by lowercase name, by the names given.
func byName(names []string, values map[string]string) map[string]string {
	named := make(map[string]string, len(names))
	for _, name := range names {
		if value, ok := values[key(name)]; ok {
			named[name] = value
		}
	}
	return named
}

// Set records and sets variables in one batch, and returns the value each then
// holds by the name given. One the game did not list is left out.
func (s *Session) Set(ctx context.Context, sets ...Set) (map[string]string, error) {
	// Take a turn.
	end, err := s.take(ctx)
	if err != nil {
		return nil, err
	}
	defer end()

	// Keep the variables the game has.
	var names, commands []string
	for _, set := range sets {
		if listed, ok := s.client.ConVar(set.Name); !ok || listed.Command {
			continue
		}
		command, ok := set.command()
		if !ok {
			return nil, errors.Errorf("the console cannot carry the value of %s", set.Name)
		}
		names, commands = append(names, set.Name), append(commands, command)
	}

	// Record, set and read them back.
	if err := s.record(ctx, names); err != nil {
		return nil, err
	}
	if _, err := s.run(ctx, strings.Join(commands, "; ")); err != nil {
		return nil, err
	}
	values, err := s.readBack(ctx, names)
	if err != nil {
		return nil, err
	}
	return byName(names, values), nil
}

// command returns the console command that sets the variable, or false when
// the console cannot carry its value: a quoted argument has no escapes.
func (s Set) command() (string, bool) {
	command := s.Name + ` "` + s.Value + `"`
	return command, !strings.ContainsAny(s.Value, "\"\n\x00") && len(command) < maxCommand
}

// KeepRendering keeps the game drawing at full rate while another window has
// the focus. Commands and screenshots wait for a frame.
func (s *Session) KeepRendering(ctx context.Context) error {
	_, err := s.Set(ctx, Set{Name: "engine_no_focus_sleep", Value: "0"})
	return err
}

// Changed returns the variables this session changed and has not restored,
// with the values they had before.
func (s *Session) Changed() []Set {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.changed)
}

// Restoration is what Restore did.
type Restoration struct {
	// Restored names the variables that hold their old values again.
	Restored []string
	// Left are the variables that do not, with the old values.
	Left []Set
}

// Restore sets every variable this session changed back to its old value, in
// one batch, the last changed first, so sv_cheats outlives the variables that
// need it. One that does not take its value stays among Changed.
func (s *Session) Restore(ctx context.Context) (*Restoration, error) {
	// Take a turn.
	end, err := s.take(ctx)
	if err != nil {
		return nil, err
	}
	defer end()

	// Set every variable the console can carry.
	changed := s.Changed()
	slices.Reverse(changed)
	var names, commands []string
	for _, old := range changed {
		if command, ok := old.command(); ok {
			names, commands = append(names, old.Name), append(commands, command)
		}
	}
	if len(commands) != 0 {
		if _, err := s.run(ctx, strings.Join(commands, "; ")); err != nil {
			return nil, err
		}
		if _, err := s.readBack(ctx, names); err != nil {
			return nil, err
		}
	}

	// The read forgot the variables that hold their old values.
	restoration := &Restoration{Left: s.Changed()}
	left := make(map[string]bool, len(restoration.Left))
	for _, old := range restoration.Left {
		left[old.Name] = true
	}
	for _, name := range names {
		if !left[name] {
			restoration.Restored = append(restoration.Restored, name)
		}
	}
	return restoration, nil
}

// quitWait is how long the game may take to exit.
const quitWait = 30 * time.Second

// Quit restores the variables and quits the game, returning once the game has
// closed the connection. The variables come first because the game saves its
// configuration as it exits.
func (s *Session) Quit(ctx context.Context) (*Restoration, error) {
	// Restore the variables, then quit.
	restoration, err := s.Restore(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "restore the game's settings before it quits")
	}
	if err := s.client.SendCommand("quit"); err != nil {
		return restoration, err
	}

	// Wait for the game to exit.
	//gostyle:timer deadline
	limit := time.NewTimer(quitWait)
	defer limit.Stop()
	select {
	case <-s.client.Done():
		return restoration, nil
	case <-limit.C:
		return restoration, errors.Errorf("the game did not exit within %s", quitWait)
	case <-ctx.Done():
		return restoration, ctx.Err()
	}
}

// run runs console text the session itself wrote and returns its lines.
// Callers hold a turn.
func (s *Session) run(ctx context.Context, commands string) ([]Line, error) {
	// Run the text, when there is any.
	if commands == "" {
		return nil, nil
	}
	output, err := s.client.Execute(ctx, commands, Execution{})
	if err != nil {
		return nil, err
	}
	if !output.Completed {
		return nil, errStalled
	}
	return output.Lines, nil
}

// query returns the values of variables by lowercase name, in one round trip
// for all of them. The game notes no change of some variables, so it asks the
// console, and takes the listed value only for one that prints none.
func (s *Session) query(ctx context.Context, names []string) (map[string]string, error) {
	// A bare name prints its variable's value.
	lines, err := s.run(ctx, strings.Join(names, "; "))
	if err != nil {
		return nil, err
	}

	// Read each value printed, or else listed.
	values := make(map[string]string, len(names))
	for _, name := range names {
		if value, ok := printedValue(lines, name); ok {
			values[key(name)] = value
		} else if listed, ok := s.client.ConVar(name); ok && listed.Valued {
			values[key(name)] = listed.Value
		}
	}
	return values, nil
}

// record keeps the values of the variables this session has not changed yet.
// Callers hold a turn.
func (s *Session) record(ctx context.Context, names []string) error {
	// Leave out those already recorded.
	recorded := make(map[string]bool)
	for _, old := range s.Changed() {
		recorded[key(old.Name)] = true
	}
	names = slices.DeleteFunc(slices.Clone(names), func(name string) bool { return recorded[key(name)] })
	if len(names) == 0 {
		return nil
	}

	// Read and keep the rest. Changing one that has no readable value would
	// lose it.
	values, err := s.query(ctx, names)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, name := range names {
		value, ok := values[key(name)]
		if !ok {
			return errors.Errorf("the game does not say what %s is, so it could not be restored", name)
		}
		s.changed = append(s.changed, Set{Name: name, Value: value})
	}
	return nil
}

// readBack returns the values of variables by lowercase name, and forgets each
// recorded one that holds its old value again. Callers hold a turn.
func (s *Session) readBack(ctx context.Context, names []string) (map[string]string, error) {
	// Read the values.
	if len(names) == 0 {
		return nil, nil
	}
	values, err := s.query(ctx, names)
	if err != nil {
		return nil, err
	}

	// Forget the variables that are as they were.
	s.mu.Lock()
	defer s.mu.Unlock()
	s.changed = slices.DeleteFunc(s.changed, func(old Set) bool {
		value, ok := values[key(old.Name)]
		return ok && sameValue(old.Value, value)
	})
	return values, nil
}
