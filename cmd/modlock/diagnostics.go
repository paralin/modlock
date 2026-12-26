package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/publish"
	"github.com/pkg/errors"
)

// logEvery is how often logs --follow asks for new lines.
const logEvery = 3 * time.Second

// resolveModSlug returns the explicit slug argument or reads mod.json in ".".
func resolveModSlug(c *cli.Context) (string, error) {
	if c.NArg() > 0 {
		return c.Args().First(), nil
	}
	manifest, err := project.ReadManifest(".")
	if err != nil {
		return "", errors.New("pass a mod slug or run inside a mod directory with mod.json")
	}
	return manifest.GetSlug(), nil
}

// reports reads a mod's problems, lobbies and logs, with the creator's sign-in
// or the mod's link.
type reports interface {
	// Diagnostics fetches the mod's problems.
	Diagnostics(ctx context.Context, slug string) (*publish.DiagnosticsResponse, error)
	// Lobbies lists the mod's active lobbies.
	Lobbies(ctx context.Context, slug string) (*publish.LobbiesResponse, error)
	// Logs fetches the mod's recent log lines, from one lobby or with one
	// substring when they are not empty.
	Logs(ctx context.Context, slug, lobby, grep string) (*publish.LogsResponse, error)
}

// openReports returns the reports of the mod the command names, and its slug.
// It reads them with the saved sign-in, or with the mod's link when there is
// none. With neither, the first read signs in.
func openReports(c *cli.Context) (reports, string, error) {
	// Use the saved sign-in.
	svc, err := hyperlineService(c.String("origin"))
	if err != nil {
		return nil, "", err
	}
	slug, slugErr := resolveModSlug(c)
	if publish.SavedSession(svc.SessionFile, svc.Origin) != nil {
		return svc, slug, slugErr
	}

	// Use the link, unless it belongs to another service than the one asked
	// for. A slug that is not linked, or no slug and no link, signs in.
	_, link, err := chooseLink(slug)
	if err == nil && (!c.IsSet("origin") || link.GetOrigin() == svc.Origin) {
		return &publish.Linked{Link: link}, link.GetSlug(), nil
	}
	return svc, slug, slugErr
}

// problemsCommand fetches symbolicated crashes and slow-frame problems.
func problemsCommand(out *printer) *cli.Command {
	return &cli.Command{
		Name:      "problems",
		Usage:     "show a mod's crashes, failures, and slow-frame stacks",
		ArgsUsage: "[SLUG]",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "origin", Value: publish.DefaultOrigin, Usage: "the publishing service origin"},
		},
		Action: func(c *cli.Context) error {
			// Read them with the sign-in or the link.
			svc, slug, err := openReports(c)
			if err != nil {
				return err
			}
			resp, err := svc.Diagnostics(c.Context, slug)
			if err != nil {
				return err
			}
			return out.document(resp, func(w io.Writer) { printProblems(w, resp.GetProblems()) })
		},
	}
}

// printProblem writes one problem with its last error, stacks and log lines.
func printProblem(w io.Writer, p *publish.Problem) {
	// Head it with what happened and how often.
	kind := "failure"
	if p.GetSlow() {
		kind = "slow"
	}
	fmt.Fprintf(w, "problem: %s\n", p.GetMessage())
	if p.GetId() != "" {
		fmt.Fprintf(w, "id: %s\n", p.GetId())
	}
	fmt.Fprintf(w, "kind: %s  release: %s  count: %d", kind, p.GetVersion(), p.GetCount())
	if p.GetSlow() {
		fmt.Fprintf(w, "  worst: %d ms", p.GetWorstMs())
	}
	fmt.Fprintln(w)

	// Show the last error, and the stacks and log lines behind it.
	if p.GetLastError() != "" {
		fmt.Fprintf(w, "last error: %s\n", p.GetLastError())
	}
	if samples := p.GetLastSamples(); len(samples.GetStacks()) > 0 {
		fmt.Fprintf(w, "hot stacks (%d samples):\n", samples.GetTotal())
		for _, s := range samples.GetStacks() {
			var frames []string
			for _, frame := range s.GetFrames() {
				frames = append(frames, describeFrame(frame, frame.GetFile()))
			}
			fmt.Fprintf(w, "  %dx  %s\n", s.GetSamples(), strings.Join(frames, " <- "))
		}
	}
	if len(p.GetLastLog()) > 0 {
		fmt.Fprintln(w, "mod log before last occurrence:")
		for _, line := range p.GetLastLog() {
			fmt.Fprintf(w, "  %s\n", line)
		}
	}
}

// perfCommand fetches per-minute perf telemetry, release comparison, and calls.
func perfCommand(out *printer) *cli.Command {
	return &cli.Command{
		Name:      "perf",
		Usage:     "show per-minute frame times, skip rates, release comparisons, and host calls",
		ArgsUsage: "[SLUG]",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "origin", Value: publish.DefaultOrigin, Usage: "the publishing service origin"},
			&cli.StringFlag{Name: "release", Usage: "filter by release version"},
			&cli.StringFlag{Name: "lobby", Usage: "filter by lobby id"},
			&cli.StringFlag{Name: "since", Value: "6h", Usage: "how far back to read (e.g. 1h, 24h)"},
			&cli.StringFlag{Name: "compare", Usage: "compare two releases by player-count band (e.g. 1.0.102,1.0.104)"},
			&cli.BoolFlag{Name: "calls", Usage: "include top host-call method and key counts"},
		},
		Action: func(c *cli.Context) error {
			// Read them with the sign-in.
			slug, err := resolveModSlug(c)
			if err != nil {
				return err
			}
			svc, err := hyperlineService(c.String("origin"))
			if err != nil {
				return err
			}
			resp, err := svc.Perf(c.Context, slug, publish.PerfQuery{
				Release: c.String("release"),
				Lobby:   c.String("lobby"),
				Since:   c.String("since"),
				Compare: c.String("compare"),
				Calls:   c.Bool("calls"),
			})
			if err != nil {
				return err
			}
			return out.document(resp, func(w io.Writer) { printPerf(w, resp) })
		},
	}
}

// lobbiesCommand lists active lobbies running the mod without player PII.
func lobbiesCommand(out *printer) *cli.Command {
	return &cli.Command{
		Name:      "lobbies",
		Usage:     "list active lobbies playing a mod (no player PII)",
		ArgsUsage: "[SLUG]",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "origin", Value: publish.DefaultOrigin, Usage: "the publishing service origin"},
		},
		Action: func(c *cli.Context) error {
			// Read them with the sign-in or the link.
			svc, slug, err := openReports(c)
			if err != nil {
				return err
			}
			resp, err := svc.Lobbies(c.Context, slug)
			if err != nil {
				return err
			}
			return out.document(resp, func(w io.Writer) { printLobbies(w, resp.GetLobbies()) })
		},
	}
}

// logsCommand prints or follows read-only mod log and [perf] lines.
func logsCommand(out *printer) *cli.Command {
	return &cli.Command{
		Name:      "logs",
		Usage:     "read or follow a mod's recent log and [perf] lines",
		ArgsUsage: "[SLUG]",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "origin", Value: publish.DefaultOrigin, Usage: "the publishing service origin"},
			&cli.StringFlag{Name: "lobby", Usage: "filter by lobby id"},
			&cli.StringFlag{Name: "grep", Usage: "filter lines containing substring"},
			&cli.BoolFlag{Name: "follow", Usage: "poll for new lines until interrupted"},
		},
		Action: func(c *cli.Context) error {
			// Read them with the sign-in or the link.
			svc, slug, err := openReports(c)
			if err != nil {
				return err
			}

			// Follow the lines, or print the ones the service holds.
			lobby, grep := c.String("lobby"), c.String("grep")
			if c.Bool("follow") {
				return followLogs(c.Context, out, svc, slug, lobby, grep)
			}
			resp, err := svc.Logs(c.Context, slug, lobby, grep)
			if err != nil {
				return err
			}
			return out.document(resp, func(w io.Writer) {
				for _, entry := range resp.GetEntries() {
					printLog(w, entry)
				}
			})
		},
	}
}

// logKey distinguishes log entries written in the same millisecond.
type logKey struct{ lobby, version, line string }

// logPrinter tracks printed log entries so repeated polls print each entry
// once, including multiple entries in the same millisecond.
type logPrinter struct {
	// last is the latest timestamp already printed.
	last int64
	// shown counts entries printed at last by key.
	shown map[logKey]int
}

// print writes entries not printed before to out.
func (p *logPrinter) print(out *printer, entries []*publish.LogEntry) error {
	found := map[logKey]int{}
	for _, entry := range entries {
		at := entry.GetAtUnixMillis()
		if at < p.last {
			continue
		}
		if at > p.last || p.shown == nil {
			p.last, p.shown = at, map[logKey]int{}
			clear(found)
		}
		key := logKey{entry.GetLobbyId(), entry.GetVersion(), entry.GetLine()}
		found[key]++
		if found[key] <= p.shown[key] {
			continue
		}
		p.shown[key]++
		if err := out.document(entry, func(w io.Writer) { printLog(w, entry) }); err != nil {
			return err
		}
	}
	return nil
}

// followLogs prints each new log line, as a document of its own for a program,
// until ctx ends.
func followLogs(ctx context.Context, out *printer, svc reports, slug, lobby, grep string) error {
	var lp logPrinter
	for {
		// Read the lines the service holds.
		resp, err := svc.Logs(ctx, slug, lobby, grep)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return err
		}

		// Print entries not printed before, preserving multiple entries in the
		// same millisecond across polls.
		if err := lp.print(out, resp.GetEntries()); err != nil {
			return err
		}

		// Ask again in a moment, because the service has no stream of a mod's
		// lines.
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(logEvery): //gostyle:timer external
		}
	}
}

// printLog writes one log line with its time, lobby and version.
func printLog(w io.Writer, entry *publish.LogEntry) {
	at := time.UnixMilli(entry.GetAtUnixMillis()).UTC().Format("15:04:05Z")
	fmt.Fprintf(w, "%s [%s %s] %s\n", at, entry.GetLobbyId(), entry.GetVersion(), entry.GetLine())
}

// printProblems writes each problem, apart from the last by a blank line.
func printProblems(w io.Writer, problems []*publish.Problem) {
	if len(problems) == 0 {
		fmt.Fprintln(w, "No problems reported.")
	}
	for i, problem := range problems {
		if i > 0 {
			fmt.Fprintln(w)
		}
		printProblem(w, problem)
	}
}

// printPerf writes a mod's frame times: the comparison of two releases, each
// minute, and the calls to the host.
func printPerf(w io.Writer, resp *publish.PerfResponse) {
	// Compare the releases.
	if len(resp.GetCompare()) > 0 {
		fmt.Fprintln(w, "BAND   VERSION   MINUTES  P50 ms  P99 ms  SKIP %  PEAK MiB")
		for _, b := range resp.GetCompare() {
			fmt.Fprintf(w, "%-6s %-9s %-8d %-7.2f %-7.2f %-7.1f %.1f\n",
				b.GetBand(), b.GetVersion(), b.GetMinutes(),
				b.GetAvgFrameP50Ms(), b.GetAvgFrameP99Ms(), b.GetSkipRatePct(),
				float64(b.GetPeakWasmMemoryBytes())/(1024*1024))
		}
		fmt.Fprintln(w)
	}

	// Show each minute.
	if len(resp.GetMinutes()) == 0 {
		fmt.Fprintln(w, "No performance minutes recorded.")
	} else {
		fmt.Fprintln(w, "TIME                 VER       PLAYERS  P50/P99/MAX ms       SKIPPED      ENG P99  HOST")
		for _, m := range resp.GetMinutes() {
			ts := time.UnixMilli(m.GetAtUnixMillis()).UTC().Format("2006-01-02 15:04:05Z")
			fmt.Fprintf(w, "%s %-9s %-8d %5.1f/%5.1f/%5.1f    %4d/%-4d    %5.1f    %s %s\n",
				ts, m.GetVersion(), m.GetPlayerCount(),
				m.GetFrameP50Ms(), m.GetFrameP99Ms(), m.GetFrameMaxMs(),
				m.GetSkipped(), m.GetFrames(), m.GetEngineWorkP99Ms(),
				m.GetRegion(), m.GetHostClass())
		}
	}

	// Show the calls to the host.
	if len(resp.GetCalls()) > 0 {
		fmt.Fprintln(w, "\nHOST CALLS (top by count):")
		for _, entry := range resp.GetCalls() {
			label := entry.GetMethod()
			if entry.GetKey() != "" {
				label += " " + entry.GetKey()
			}
			fmt.Fprintf(w, "  %-10s %10d calls  (%d failed, %d refused)  %s\n",
				entry.GetVersion(), entry.GetCalls(), entry.GetFailed(), entry.GetRefused(), label)
		}
	}
}

// printLobbies writes the active lobbies, one to a row.
func printLobbies(w io.Writer, lobbies []*publish.LiveLobby) {
	if len(lobbies) == 0 {
		fmt.Fprintln(w, "No active lobbies.")
		return
	}
	fmt.Fprintln(w, "LOBBY                       VER       PLAYERS  P99 ms  SKIP %  REGION")
	for _, l := range lobbies {
		fmt.Fprintf(w, "%-27s %-9s %-8d %-7.2f %-7.1f %s (%s)\n",
			l.GetLobbyId(), l.GetVersion(), l.GetPlayerCount(),
			l.GetFrameP99Ms(), l.GetSkipRatePct(), l.GetRegion(), l.GetHostClass())
	}
}
