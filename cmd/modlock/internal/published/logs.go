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
	var printer logPrinter
	for {
		resp, err := svc.Logs(c.Context, slug, c.String("lobby"), c.String("grep"))
		if err != nil {
			return err
		}
		if c.Bool("json") && !c.Bool("follow") {
			return writeJSON(os.Stdout, resp)
		}
		printer.print(os.Stdout, resp.GetEntries(), c.Bool("json"))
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

// logKey tells apart the log entries of one millisecond.
type logKey struct{ lobby, version, line string }

// logPrinter prints each log entry once, though the service repeats the recent
// ones in every answer.
type logPrinter struct {
	// last is the time of the latest entry printed, in Unix milliseconds.
	last int64
	// shown counts the entries printed for that millisecond. A later answer
	// can add to them, in any order.
	shown map[logKey]int
}

// print prints the entries, oldest first, that it has not printed before, as
// text or as JSON.
func (p *logPrinter) print(w io.Writer, entries []*modpublish.LogEntry, asJSON bool) {
	// Count this answer's entries of the last millisecond, since a mod can log
	// the same line twice in one.
	found := map[logKey]int{}
	for _, e := range entries {
		// Skip an entry older than the latest, and start over at a later one.
		at := e.GetAtUnixMillis()
		if at < p.last {
			continue
		}
		if at > p.last || p.shown == nil {
			p.last, p.shown = at, map[logKey]int{}
			clear(found)
		}

		// Skip an entry printed before.
		key := logKey{e.GetLobbyId(), e.GetVersion(), e.GetLine()}
		found[key]++
		if found[key] <= p.shown[key] {
			continue
		}
		p.shown[key]++

		// Print the line with where it is from.
		if asJSON {
			_ = writeJSON(w, e)
			continue
		}
		clock := time.UnixMilli(at).UTC().Format("15:04:05Z")
		fmt.Fprintf(w, "%s [%s %s] %s\n", clock, e.GetLobbyId(), e.GetVersion(), e.GetLine())
	}
}
