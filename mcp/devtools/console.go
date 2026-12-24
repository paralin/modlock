package devtools

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/paralin/modlock/mcp"
	"github.com/paralin/modlock/source2/vconsole"
	"github.com/pkg/errors"
)

// consoleArgs are client_console's arguments.
type consoleArgs struct {
	// Commands are the commands, apart by semicolons or line breaks.
	Commands string `json:"commands" doc:"The commands, such as: sv_cheats 1; noclip"`
	// TimeoutSeconds bounds the run, or is zero for the default.
	TimeoutSeconds float64 `json:"timeout_seconds,omitempty" min:"0" max:"600" doc:"How long the commands may take. Default: 15."`
	// QuietSeconds is how long the output must pause before it counts as over.
	QuietSeconds float64 `json:"quiet_seconds,omitempty" min:"0" max:"60" doc:"Keep collecting output until none arrives for this long, for a command that goes on in later frames, such as a map load."`
}

// clientConsole runs console commands.
func (t *Tools) clientConsole(ctx context.Context, args consoleArgs) (*mcp.Result, error) {
	// Run them.
	session, end, err := t.client.act(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	ran, err := session.Run(ctx, args.Commands, vconsole.Execution{Timeout: seconds(args.TimeoutSeconds), Quiet: seconds(args.QuietSeconds)})
	if err != nil {
		return nil, err
	}

	// Print the output, then what went wrong.
	var lines []string
	for _, line := range ran.Lines {
		lines = append(lines, line.Text)
	}
	result := mcp.Text(strings.Join(lines, "\n"))
	result.IsError = !ran.Completed
	if notes := remarks(ran); len(notes) != 0 {
		result.AddText(strings.Join(notes, "\n"))
	}
	return result, nil
}

// remarks says what did not go as the commands asked, one line each.
func remarks(ran *vconsole.Result) []string {
	// Name the commands and values the game did not take.
	var notes []string
	if len(ran.Unknown) != 0 {
		notes = append(notes, "the game has no command "+strings.Join(ran.Unknown, ", "))
	}
	for _, mismatch := range ran.Mismatches {
		notes = append(notes, fmt.Sprintf("%s holds %q, not %q", mismatch.Name, mismatch.Value, mismatch.Asked))
	}

	// Say when the output is not all of it.
	switch {
	case !ran.Completed:
		notes = append(notes, "the game did not finish the commands in time; it runs them only while it draws, and not while a map loads")
	case ran.Cut:
		notes = append(notes, "the output still went on when the time ran out")
	}
	return notes
}

// clientLogArgs are client_log's arguments.
type clientLogArgs struct {
	// After leaves out lines up to this sequence.
	After uint64 `json:"after,omitempty" doc:"Read only lines with a higher sequence."`
	// Channel is the only channel to read, or empty for all.
	Channel string `json:"channel,omitempty" doc:"Read only one channel, such as Panorama."`
	// Contains is text each line must hold, whatever its case.
	Contains string `json:"contains,omitempty" doc:"Read only lines with this text, whatever its case."`
	// MinSeverity is the least serious line to read, or empty for all.
	MinSeverity string `json:"min_severity,omitempty" enum:"more_detailed,detailed,message,warning,assert,error" doc:"Read only lines at least this serious."`
	// NoHistory leaves out what the client logged before the tools connected.
	NoHistory bool `json:"no_history,omitempty" doc:"Leave out what the client logged before the tools connected."`
	// Limit is the most lines to return, or zero for defaultLines.
	Limit int `json:"limit,omitempty" min:"1" max:"1000" doc:"The most lines to return, the newest ones. Default: 100."`
	// WaitSeconds bounds the wait for a first line.
	WaitSeconds float64 `json:"wait_seconds,omitempty" min:"0" max:"600" doc:"How long to wait for a line when there is none yet."`
}

// clientLog reads the client's log. It takes no turn, so it answers while a
// command runs.
func (t *Tools) clientLog(ctx context.Context, args clientLogArgs) (*mcp.Result, error) {
	// Choose the lines.
	session, err := t.client.current()
	if err != nil {
		return nil, err
	}
	filter := vconsole.Filter{After: args.After, Channel: args.Channel, Contains: args.Contains, NoHistory: args.NoHistory}
	if args.MinSeverity != "" {
		if filter.MinSeverity, err = vconsole.ParseSeverity(args.MinSeverity); err != nil {
			return nil, err
		}
	}

	// Wait for the first one, without failing when none comes.
	client := session.Client()
	if args.WaitSeconds != 0 {
		limited, done := context.WithTimeout(ctx, seconds(args.WaitSeconds))
		defer done()
		if _, err := client.WaitForLine(limited, filter); err != nil && limited.Err() == nil {
			return nil, err
		}
	}
	chosen := client.Log().Newest(vconsole.LogCapacity, filter)

	// Print the newest.
	omitted := max(0, len(chosen)-cmp.Or(args.Limit, defaultLines))
	var lines []string
	for _, line := range chosen[omitted:] {
		lines = append(lines, fmt.Sprintf("%d %s [%s] %s", line.Sequence, line.Severity, line.Channel, line.Text))
	}
	return logResult(lines, omitted, client.Log().Last()), nil
}

// defaultFound is how many search results client_cvars returns by default.
const defaultFound = 50

// cvarsArgs are client_cvars's arguments.
type cvarsArgs struct {
	// Search is text to look for in names and help, or empty.
	Search string `json:"search,omitempty" doc:"List the variables and commands whose name or help holds this text."`
	// Names are the variables to read.
	Names []string `json:"names,omitempty" doc:"Read these variables' current values."`
	// Set holds the variables to set, by name.
	Set map[string]string `json:"set,omitempty" doc:"Set variables, by name."`
	// Limit is the most search results, or zero for defaultFound.
	Limit int `json:"limit,omitempty" min:"1" max:"500" doc:"The most search results. Default: 50."`
}

// cvar is a console variable or command in a result.
type cvar struct {
	// Name is what the console calls it.
	Name string `json:"name"`
	// Value is a variable's value as the client listed it.
	Value string `json:"value,omitempty"`
	// Default is a variable's own value.
	Default string `json:"default,omitempty"`
	// Min is the least a number may be, or empty.
	Min string `json:"min,omitempty"`
	// Max is the most a number may be, or empty.
	Max string `json:"max,omitempty"`
	// Enum lists the names of the values it takes, or is empty.
	Enum []string `json:"values,omitempty"`
	// Command is set for a command.
	Command bool `json:"command,omitempty"`
	// Hidden is set for one the game keeps out of its own lists.
	Hidden bool `json:"hidden,omitempty"`
	// Help is the game's own description.
	Help string `json:"help,omitempty"`
}

// clientCvars sets, reads and searches console variables, in that order.
func (t *Tools) clientCvars(ctx context.Context, args cvarsArgs) (*mcp.Result, error) {
	// Search what the client listed as it connected, which takes no turn.
	if args.Search == "" && len(args.Names) == 0 && len(args.Set) == 0 {
		return nil, errors.New("give search, names or set")
	}
	described := map[string]any{}
	if args.Search != "" {
		session, err := t.client.current()
		if err != nil {
			return nil, err
		}
		found, omitted := search(session.Client().ConVars(), args.Search, cmp.Or(args.Limit, defaultFound))
		described["found"] = found
		if omitted != 0 {
			described["left_out"] = omitted
		}
	}
	if len(args.Names) == 0 && len(args.Set) == 0 {
		return mcp.JSON(described)
	}

	// Set and read the variables, and name those the game does not have.
	session, end, err := t.client.act(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	values, err := exchange(ctx, session, args.Set, args.Names)
	if err != nil {
		return nil, err
	}
	described["values"] = values
	if unknown := missing(values, slices.Concat(args.Names, slices.Sorted(maps.Keys(args.Set)))); len(unknown) != 0 {
		described["unknown"] = unknown
	}
	return mcp.JSON(described)
}

// exchange sets the variables in set, reads those in names, and returns the
// value each of them then holds.
func exchange(ctx context.Context, session *vconsole.Session, set map[string]string, names []string) (map[string]string, error) {
	// Set the variables in the order of their names, which is the same each
	// time.
	values := map[string]string{}
	if len(set) != 0 {
		var sets []vconsole.Set
		for _, name := range slices.Sorted(maps.Keys(set)) {
			sets = append(sets, vconsole.Set{Name: name, Value: set[name]})
		}
		took, err := session.Set(ctx, sets...)
		if err != nil {
			return nil, err
		}
		maps.Copy(values, took)
	}

	// Read the others.
	read, err := session.Get(ctx, names...)
	if err != nil {
		return nil, err
	}
	maps.Copy(values, read)
	return values, nil
}

// missing returns each of names without a value once, in order.
func missing(values map[string]string, names []string) []string {
	var unknown []string
	seen := map[string]bool{}
	for _, name := range names {
		if _, ok := values[name]; !ok && !seen[name] {
			unknown = append(unknown, name)
			seen[name] = true
		}
	}
	return unknown
}

// search returns up to limit of the entries whose name holds text and then of
// those whose help does, and how many more there are.
func search(entries []vconsole.ConVar, text string, limit int) ([]cvar, int) {
	// Match names before help.
	text = strings.ToLower(text)
	var named, helped []cvar
	for _, entry := range entries {
		found := cvar{
			Name: entry.Name, Value: entry.Value, Default: entry.Default, Min: entry.Min, Max: entry.Max,
			Enum: entry.Enum, Command: entry.Command, Hidden: entry.Hidden(), Help: entry.Help,
		}
		switch {
		case strings.Contains(strings.ToLower(entry.Name), text):
			named = append(named, found)
		case strings.Contains(strings.ToLower(entry.Help), text):
			helped = append(helped, found)
		}
	}

	// Sort each group, and show as many as fit.
	byName := func(a, b cvar) int { return cmp.Compare(a.Name, b.Name) }
	slices.SortFunc(named, byName)
	slices.SortFunc(helped, byName)
	found := slices.Concat(named, helped)
	shown := min(limit, len(found))
	return append([]cvar{}, found[:shown]...), len(found) - shown
}
