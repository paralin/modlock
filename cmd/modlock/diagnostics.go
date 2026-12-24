package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/account"
	"github.com/paralin/modlock/project"
	modpublish "github.com/paralin/modlock/publish"
	"github.com/pkg/errors"
)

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
	Diagnostics(ctx context.Context, slug string) (*modpublish.DiagnosticsResponse, error)
	// Lobbies lists the mod's active lobbies.
	Lobbies(ctx context.Context, slug string) (*modpublish.LobbiesResponse, error)
	// Logs fetches the mod's recent log lines, from one lobby or with one
	// substring when they are not empty.
	Logs(ctx context.Context, slug, lobby, grep string) (*modpublish.LogsResponse, error)
}

// openReports returns the reports of the mod the command names, and its slug.
// It reads them with the saved sign-in, or with the mod's link when there is
// none. With neither, the first read signs in.
func openReports(c *cli.Context) (reports, string, error) {
	// Use the saved sign-in.
	svc, err := account.Service(c.String("origin"))
	if err != nil {
		return nil, "", err
	}
	slug, slugErr := resolveModSlug(c)
	if modpublish.SavedSession(svc.SessionFile, svc.Origin) != nil {
		return svc, slug, slugErr
	}

	// Use the link, unless it belongs to another service than the one asked
	// for. A slug that is not linked, or no slug and no link, signs in.
	_, link, err := chooseLink(slug)
	if err == nil && (!c.IsSet("origin") || link.GetOrigin() == svc.Origin) {
		return &modpublish.Linked{Link: link}, link.GetSlug(), nil
	}
	return svc, slug, slugErr
}

// problemsCommand fetches symbolicated crashes and slow-frame problems.
func problemsCommand() *cli.Command {
	return &cli.Command{
		Name:      "problems",
		Usage:     "show a mod's crashes, failures, and slow-frame stacks",
		ArgsUsage: "[SLUG]",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "origin", Value: modpublish.DefaultOrigin, Usage: "the publishing service origin"},
		},
		Action: func(c *cli.Context) error {
			svc, slug, err := openReports(c)
			if err != nil {
				return err
			}
			resp, err := svc.Diagnostics(c.Context, slug)
			if err != nil {
				return err
			}
			if c.Bool("json") {
				return writeJSON(os.Stdout, resp)
			}
			if len(resp.GetProblems()) == 0 {
				_, err = fmt.Fprintln(os.Stdout, "No problems reported.")
				return err
			}
			for i, p := range resp.GetProblems() {
				if i > 0 {
					fmt.Fprintln(os.Stdout)
				}
				printProblem(os.Stdout, p)
			}
			return nil
		},
	}
}

// printProblem writes one problem with its last error, stacks and log lines.
func printProblem(w io.Writer, p *modpublish.Problem) {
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
			for _, f := range s.GetFrames() {
				name := f.GetFunction()
				if name == "" {
					name = "<anonymous>"
				}
				if f.GetFile() != "" {
					if f.GetLine() > 0 {
						name = fmt.Sprintf("%s (%s:%d)", name, f.GetFile(), f.GetLine())
					} else {
						name = fmt.Sprintf("%s (%s)", name, f.GetFile())
					}
				}
				frames = append(frames, name)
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
func perfCommand() *cli.Command {
	return &cli.Command{
		Name:      "perf",
		Usage:     "show per-minute frame times, skip rates, release comparisons, and host calls",
		ArgsUsage: "[SLUG]",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "origin", Value: modpublish.DefaultOrigin, Usage: "the publishing service origin"},
			&cli.StringFlag{Name: "release", Usage: "filter by release version"},
			&cli.StringFlag{Name: "lobby", Usage: "filter by lobby id"},
			&cli.StringFlag{Name: "since", Value: "6h", Usage: "how far back to read (e.g. 1h, 24h)"},
			&cli.StringFlag{Name: "compare", Usage: "compare two releases by player-count band (e.g. 1.0.102,1.0.104)"},
			&cli.BoolFlag{Name: "calls", Usage: "include top host-call method and key counts"},
		},
		Action: func(c *cli.Context) error {
			slug, err := resolveModSlug(c)
			if err != nil {
				return err
			}
			svc, err := account.Service(c.String("origin"))
			if err != nil {
				return err
			}
			resp, err := svc.Perf(c.Context, slug, modpublish.PerfQuery{
				Release: c.String("release"),
				Lobby:   c.String("lobby"),
				Since:   c.String("since"),
				Compare: c.String("compare"),
				Calls:   c.Bool("calls"),
			})
			if err != nil {
				return err
			}
			if c.Bool("json") {
				return writeJSON(os.Stdout, resp)
			}
			if len(resp.GetCompare()) > 0 {
				fmt.Fprintln(os.Stdout, "BAND   VERSION   MINUTES  P50 ms  P99 ms  SKIP %  PEAK MiB")
				for _, b := range resp.GetCompare() {
					fmt.Fprintf(os.Stdout, "%-6s %-9s %-8d %-7.2f %-7.2f %-7.1f %.1f\n",
						b.GetBand(), b.GetVersion(), b.GetMinutes(),
						b.GetAvgFrameP50Ms(), b.GetAvgFrameP99Ms(), b.GetSkipRatePct(),
						float64(b.GetPeakWasmMemoryBytes())/(1024*1024))
				}
				fmt.Fprintln(os.Stdout)
			}
			if len(resp.GetMinutes()) == 0 {
				fmt.Fprintln(os.Stdout, "No performance minutes recorded.")
			} else {
				fmt.Fprintln(os.Stdout, "TIME                 VER       PLAYERS  P50/P99/MAX ms       SKIPPED      ENG P99  HOST")
				for _, m := range resp.GetMinutes() {
					ts := time.UnixMilli(m.GetAtUnixMillis()).UTC().Format("2006-01-02 15:04:05Z")
					fmt.Fprintf(os.Stdout, "%s %-9s %-8d %5.1f/%5.1f/%5.1f    %4d/%-4d    %5.1f    %s %s\n",
						ts, m.GetVersion(), m.GetPlayerCount(),
						m.GetFrameP50Ms(), m.GetFrameP99Ms(), m.GetFrameMaxMs(),
						m.GetSkipped(), m.GetFrames(), m.GetEngineWorkP99Ms(),
						m.GetRegion(), m.GetHostClass())
				}
			}
			if len(resp.GetCalls()) > 0 {
				fmt.Fprintln(os.Stdout, "\nHOST CALLS (top by count):")
				for _, entry := range resp.GetCalls() {
					label := entry.GetMethod()
					if entry.GetKey() != "" {
						label += " " + entry.GetKey()
					}
					fmt.Fprintf(os.Stdout, "  %-10s %10d calls  (%d failed, %d refused)  %s\n",
						entry.GetVersion(), entry.GetCalls(), entry.GetFailed(), entry.GetRefused(), label)
				}
			}
			return nil
		},
	}
}

// lobbiesCommand lists active lobbies running the mod without player PII.
func lobbiesCommand() *cli.Command {
	return &cli.Command{
		Name:      "lobbies",
		Usage:     "list active lobbies playing a mod (no player PII)",
		ArgsUsage: "[SLUG]",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "origin", Value: modpublish.DefaultOrigin, Usage: "the publishing service origin"},
		},
		Action: func(c *cli.Context) error {
			svc, slug, err := openReports(c)
			if err != nil {
				return err
			}
			resp, err := svc.Lobbies(c.Context, slug)
			if err != nil {
				return err
			}
			if c.Bool("json") {
				return writeJSON(os.Stdout, resp)
			}
			if len(resp.GetLobbies()) == 0 {
				_, err = fmt.Fprintln(os.Stdout, "No active lobbies.")
				return err
			}
			fmt.Fprintln(os.Stdout, "LOBBY                       VER       PLAYERS  P99 ms  SKIP %  REGION")
			for _, l := range resp.GetLobbies() {
				fmt.Fprintf(os.Stdout, "%-27s %-9s %-8d %-7.2f %-7.1f %s (%s)\n",
					l.GetLobbyId(), l.GetVersion(), l.GetPlayerCount(),
					l.GetFrameP99Ms(), l.GetSkipRatePct(), l.GetRegion(), l.GetHostClass())
			}
			return nil
		},
	}
}

// logsCommand prints or follows read-only mod log and [perf] lines.
func logsCommand() *cli.Command {
	return &cli.Command{
		Name:      "logs",
		Usage:     "read or follow a mod's recent log and [perf] lines",
		ArgsUsage: "[SLUG]",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "origin", Value: modpublish.DefaultOrigin, Usage: "the publishing service origin"},
			&cli.StringFlag{Name: "lobby", Usage: "filter by lobby id"},
			&cli.StringFlag{Name: "grep", Usage: "filter lines containing substring"},
			&cli.BoolFlag{Name: "follow", Usage: "poll for new lines until interrupted"},
		},
		Action: func(c *cli.Context) error {
			svc, slug, err := openReports(c)
			if err != nil {
				return err
			}
			var lastTs int64
			for {
				resp, err := svc.Logs(c.Context, slug, c.String("lobby"), c.String("grep"))
				if err != nil {
					return err
				}
				if c.Bool("json") && !c.Bool("follow") {
					return writeJSON(os.Stdout, resp)
				}
				for _, e := range resp.GetEntries() {
					if e.GetAtUnixMillis() <= lastTs {
						continue
					}
					lastTs = e.GetAtUnixMillis()
					if c.Bool("json") {
						_ = writeJSON(os.Stdout, e)
					} else {
						ts := time.UnixMilli(e.GetAtUnixMillis()).UTC().Format("15:04:05Z")
						fmt.Fprintf(os.Stdout, "%s [%s %s] %s\n", ts, e.GetLobbyId(), e.GetVersion(), e.GetLine())
					}
				}
				if !c.Bool("follow") {
					return nil
				}
				select {
				case <-c.Context.Done():
					return nil
				case <-time.After(3 * time.Second):
				}
			}
		},
	}
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
