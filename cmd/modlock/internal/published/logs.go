package published

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/aperturerobotics/cli"
	modpublish "github.com/paralin/modlock/publish"
)

// followEvery is how often logs asks the service for new lines, which sends
// none by itself.
const followEvery = 3 * time.Second

// LogsCommand prints or follows read-only mod log and [perf] lines.
func LogsCommand() *cli.Command {
	return &cli.Command{
		Name:      "logs",
		Usage:     "read or follow a mod's recent log and [perf] lines",
		ArgsUsage: "[SLUG]",
		Flags: []cli.Flag{
			originFlag,
			&cli.StringFlag{Name: "lobby", Usage: "filter by lobby id"},
			&cli.StringFlag{Name: "grep", Usage: "filter lines containing substring"},
			&cli.BoolFlag{Name: "follow", Usage: "poll for new lines until interrupted"},
		},
		Action: showLogs,
	}
}

// showLogs prints the lines the command's flags choose, and with --follow the
// new ones until interrupted.
func showLogs(c *cli.Context) error {
	// Find the mod's reports.
	svc, slug, err := openReports(c)
	if err != nil {
		return err
	}

	// Print the recent lines, then the new ones after each wait.
	//gostyle:timer external
	again := time.NewTicker(followEvery)
	defer again.Stop()
	var last int64
	for {
		resp, err := svc.Logs(c.Context, slug, c.String("lobby"), c.String("grep"))
		if err != nil {
			return err
		}
		if c.Bool("json") && !c.Bool("follow") {
			return writeJSON(os.Stdout, resp)
		}
		last = printLogs(os.Stdout, resp.GetEntries(), last, c.Bool("json"))
		if !c.Bool("follow") {
			return nil
		}
		select {
		case <-c.Context.Done():
			return nil
		case <-again.C:
		}
	}
}

// printLogs prints the entries later than last, in Unix milliseconds, as text
// or as JSON, and returns the time of the latest.
func printLogs(w io.Writer, entries []*modpublish.LogEntry, last int64, asJSON bool) int64 {
	for _, e := range entries {
		// Skip a line printed before.
		if e.GetAtUnixMillis() <= last {
			continue
		}
		last = e.GetAtUnixMillis()

		// Print the line with where it is from.
		if asJSON {
			_ = writeJSON(w, e)
			continue
		}
		at := time.UnixMilli(last).UTC().Format("15:04:05Z")
		fmt.Fprintf(w, "%s [%s %s] %s\n", at, e.GetLobbyId(), e.GetVersion(), e.GetLine())
	}
	return last
}
