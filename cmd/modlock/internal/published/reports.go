package published

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/account"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/project"
	modpublish "github.com/paralin/modlock/publish"
	"github.com/pkg/errors"
)

// originFlag chooses the service that holds a mod's reports.
var originFlag = &cli.StringFlag{Name: "origin", Value: modpublish.DefaultOrigin, Usage: "the publishing service origin"}

// modSlug returns the explicit slug argument or reads mod.json in ".".
func modSlug(c *cli.Context) (string, error) {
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
	slug, slugErr := modSlug(c)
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

// ProblemsCommand fetches symbolicated crashes and slow-frame problems.
func ProblemsCommand() *cli.Command {
	return &cli.Command{
		Name:      "problems",
		Usage:     "show a mod's crashes, failures, and slow-frame stacks",
		ArgsUsage: "[SLUG]",
		Flags:     []cli.Flag{originFlag},
		Action: func(c *cli.Context) error {
			// Fetch the problems.
			svc, slug, err := openReports(c)
			if err != nil {
				return err
			}
			resp, err := svc.Diagnostics(c.Context, slug)
			if err != nil {
				return err
			}

			// Print each one.
			if c.Bool("json") {
				return writeJSON(os.Stdout, resp)
			}
			if len(resp.GetProblems()) == 0 {
				fmt.Fprintln(os.Stdout, "No problems reported.")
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
				frames = append(frames, output.FrameName(f.GetFunction(), f.GetFile(), f.GetLine()))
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

// LobbiesCommand lists active lobbies running the mod without player PII.
func LobbiesCommand() *cli.Command {
	return &cli.Command{
		Name:      "lobbies",
		Usage:     "list active lobbies playing a mod (no player PII)",
		ArgsUsage: "[SLUG]",
		Flags:     []cli.Flag{originFlag},
		Action: func(c *cli.Context) error {
			// Fetch the lobbies.
			svc, slug, err := openReports(c)
			if err != nil {
				return err
			}
			resp, err := svc.Lobbies(c.Context, slug)
			if err != nil {
				return err
			}

			// Print a row for each.
			if c.Bool("json") {
				return writeJSON(os.Stdout, resp)
			}
			if len(resp.GetLobbies()) == 0 {
				fmt.Fprintln(os.Stdout, "No active lobbies.")
				return nil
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

// writeJSON writes v to w as indented JSON.
func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
