package published

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/account"
	modpublish "github.com/paralin/modlock/publish"
)

// PerfCommand fetches per-minute perf telemetry, release comparison, and calls.
func PerfCommand() *cli.Command {
	return &cli.Command{
		Name:      "perf",
		Usage:     "show per-minute frame times, skip rates, release comparisons, and host calls",
		ArgsUsage: "[SLUG]",
		Flags: []cli.Flag{
			originFlag,
			&cli.StringFlag{Name: "release", Usage: "filter by release version"},
			&cli.StringFlag{Name: "lobby", Usage: "filter by lobby id"},
			&cli.StringFlag{Name: "since", Value: "6h", Usage: "how far back to read (e.g. 1h, 24h)"},
			&cli.StringFlag{Name: "compare", Usage: "compare two releases by player-count band (e.g. 1.0.102,1.0.104)"},
			&cli.BoolFlag{Name: "calls", Usage: "include top host-call method and key counts"},
		},
		Action: func(c *cli.Context) error {
			// Fetch the minutes. Only the saved sign-in reads them.
			slug, err := modSlug(c)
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

			// Print a table for each part.
			if c.Bool("json") {
				return writeJSON(os.Stdout, resp)
			}
			printCompare(os.Stdout, resp.GetCompare())
			printMinutes(os.Stdout, resp.GetMinutes())
			printCalls(os.Stdout, resp.GetCalls())
			return nil
		},
	}
}

// printCompare prints two releases side by side, by player-count band, or
// nothing when none were compared.
func printCompare(w io.Writer, bands []*modpublish.PerfBandSummary) {
	if len(bands) == 0 {
		return
	}
	fmt.Fprintln(w, "BAND   VERSION   MINUTES  P50 ms  P99 ms  SKIP %  PEAK MiB")
	for _, b := range bands {
		fmt.Fprintf(w, "%-6s %-9s %-8d %-7.2f %-7.2f %-7.1f %.1f\n",
			b.GetBand(), b.GetVersion(), b.GetMinutes(),
			b.GetAvgFrameP50Ms(), b.GetAvgFrameP99Ms(), b.GetSkipRatePct(),
			float64(b.GetPeakWasmMemoryBytes())/(1024*1024))
	}
	fmt.Fprintln(w)
}

// printMinutes prints each minute of the mod's frames.
func printMinutes(w io.Writer, minutes []*modpublish.PerfMinute) {
	if len(minutes) == 0 {
		fmt.Fprintln(w, "No performance minutes recorded.")
		return
	}
	fmt.Fprintln(w, "TIME                 VER       PLAYERS  P50/P99/MAX ms       SKIPPED      ENG P99  HOST")
	for _, m := range minutes {
		ts := time.UnixMilli(m.GetAtUnixMillis()).UTC().Format("2006-01-02 15:04:05Z")
		fmt.Fprintf(w, "%s %-9s %-8d %5.1f/%5.1f/%5.1f    %4d/%-4d    %5.1f    %s %s\n",
			ts, m.GetVersion(), m.GetPlayerCount(),
			m.GetFrameP50Ms(), m.GetFrameP99Ms(), m.GetFrameMaxMs(),
			m.GetSkipped(), m.GetFrames(), m.GetEngineWorkP99Ms(),
			m.GetRegion(), m.GetHostClass())
	}
}

// printCalls prints the host calls made most, or nothing without any.
func printCalls(w io.Writer, calls []*modpublish.PerfCallEntry) {
	if len(calls) == 0 {
		return
	}
	fmt.Fprintln(w, "\nHOST CALLS (top by count):")
	for _, entry := range calls {
		label := entry.GetMethod()
		if entry.GetKey() != "" {
			label += " " + entry.GetKey()
		}
		fmt.Fprintf(w, "  %-10s %10d calls  (%d failed, %d refused)  %s\n",
			entry.GetVersion(), entry.GetCalls(), entry.GetFailed(), entry.GetRefused(), label)
	}
}
