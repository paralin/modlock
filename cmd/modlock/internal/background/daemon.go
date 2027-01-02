// Package background runs, shows and connects to the process that holds this
// PC's mod store and peer.
package background

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/aperturerobotics/cli"
	"github.com/aperturerobotics/starpc/srpc"
	"github.com/paralin/modlock/cmd/modlock/internal/account"
	"github.com/paralin/modlock/cmd/modlock/internal/daemon"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/space"
	"github.com/paralin/modlock/cmd/modlock/internal/space/lfs"
	"github.com/paralin/modlock/peernet"
	"github.com/paralin/modlock/publish"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

// idle is how long the daemon stays up with no modlock process using it.
const idle = 10 * time.Minute

// stopTimeout bounds stopping the daemon as a command exits, after the command
// context may have ended.
const stopTimeout = 30 * time.Second

// StopOnExitFlag asks a command that connects to the daemon to stop it when the
// command ends, instead of leaving it for the idle timeout.
var StopOnExitFlag = &cli.BoolFlag{
	Name:  "stop-daemon-on-exit",
	Usage: "stop the daemon when this command ends, instead of leaving it for the idle timeout",
}

// Command runs, shows and stops the background process that holds this
// PC's mod store and peer.
func Command(out *output.Printer) *cli.Command {
	return &cli.Command{
		Name:  "daemon",
		Usage: "run the background process that holds this PC's mod store; modlock starts it when needed",
		Flags: []cli.Flag{
			&cli.DurationFlag{Name: "idle", Value: idle, Usage: "stop after this long with no modlock process using it"},
			&cli.StringFlag{Name: "origin", Value: publish.DefaultOrigin, Usage: "the Hyperline service that introduces this PC's peer to others"},
		},
		Action: func(c *cli.Context) error {
			return serve(c.Context, out, c.String("origin"), c.Duration("idle"))
		},
		Subcommands: []*cli.Command{
			{
				Name:   "status",
				Usage:  "start the daemon if it is not running and show it",
				Action: func(c *cli.Context) error { return showStatus(c.Context, out) },
			},
			{
				Name:      "probe",
				Usage:     "link this PC's peer to another and measure the round trip",
				ArgsUsage: "PEER",
				Action:    func(c *cli.Context) error { return probe(c.Context, out, c.Args().First()) },
			},
			{
				Name:   "stop",
				Usage:  "stop the daemon; the next command that needs it starts it again",
				Action: func(c *cli.Context) error { return stop(c.Context, out) },
			},
		},
	}
}

// serve runs this PC's daemon until ctx ends or no modlock process has used it
// for idle, with its peer signaling at origin.
func serve(ctx context.Context, out *output.Printer, origin string, idle time.Duration) error {
	// Find the state directory.
	dir, err := daemon.Dir()
	if err != nil {
		return err
	}

	// Register the PC's peer on the daemon's services.
	peer, err := newPeer(dir, origin)
	if err != nil {
		return err
	}
	mux := srpc.NewMux()
	if err := peer.Register(mux); err != nil {
		return err
	}

	// Register the Space's LFS objects beside it.
	objects := lfs.NewServer()
	if err := objects.Register(mux); err != nil {
		return err
	}

	// Serve them, unless another daemon already does. The peer and
	// the Space open their files only once this daemon holds the
	// directory.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	le := logrus.NewEntry(logrus.StandardLogger())
	err = daemon.Serve(ctx, dir, out.Version, idle, mux, func() {
		daemon.Ready()
		go runPeer(ctx, le, peer)
		go runSpace(ctx, le, filepath.Join(dir, "space.s4db"), objects)
	})
	if errors.Is(err, daemon.ErrRunning) {
		out.Note("a modlock daemon already runs; modlock daemon status shows it")
		return nil
	}
	return err
}

// showStatus prints the daemon's process and its peer, starting the daemon
// when it is not running.
func showStatus(ctx context.Context, out *output.Printer) error {
	// Connect, starting the daemon when needed.
	client, err := Connect(ctx, out.Version)
	if err != nil {
		return err
	}
	defer client.Close()

	// Show the daemon's process, release and clients.
	status := client.Status()
	out.Field("pid", strconv.FormatUint(uint64(status.GetPid()), 10))
	out.Field("release", status.GetVersion())
	out.Field("since", time.UnixMilli(status.GetStartedUnixMs()).Format(time.DateTime))
	out.Field("clients", strconv.FormatUint(uint64(status.GetClients()), 10))

	// Show its peer and where it stands with signaling.
	peer, err := peernet.NewSRPCPeerNetClient(client.RPC()).GetPeer(ctx, &peernet.GetPeerRequest{})
	if err != nil {
		return err
	}
	out.Field("peer", peer.GetPeerId())
	out.Field("signaling", admissionText(peer))
	return nil
}

// probe links this PC's peer to remote, another PC's, and prints the round
// trip between them.
func probe(ctx context.Context, out *output.Printer, remote string) error {
	// Connect to the daemon, which holds this PC's peer.
	if remote == "" {
		return errors.New("name the other PC's peer, which modlock daemon status shows there")
	}
	client, err := Connect(ctx, out.Version)
	if err != nil {
		return err
	}
	defer client.Close()

	// Probe the other peer and show the link.
	link, err := peernet.NewSRPCPeerNetClient(client.RPC()).Probe(ctx, &peernet.ProbeRequest{PeerId: remote})
	if err != nil {
		return err
	}
	out.Field("round trip", (time.Duration(link.GetRttUs()) * time.Microsecond).String())
	return nil
}

// stop ends the daemon, if one runs.
func stop(ctx context.Context, out *output.Printer) error {
	running, err := stopDaemon(ctx)
	if err == nil && !running {
		out.Note("no modlock daemon is running")
	}
	return err
}

// Stop stops the daemon if one runs, waiting for it to exit. It does nothing
// when no daemon runs and creates no state directory.
func Stop(ctx context.Context) error {
	_, err := stopDaemon(ctx)
	return err
}

// stopDaemon stops the daemon if one runs, and reports whether one was running.
func stopDaemon(ctx context.Context) (bool, error) {
	// Find the state directory.
	dir, err := daemon.Dir()
	if err != nil {
		return false, err
	}

	// A PC that never ran a daemon has no state directory.
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}

	// Stop its daemon.
	return daemon.Stop(ctx, dir)
}

// StopOnExit returns the cleanup a command defers at its start when it accepts
// StopOnExitFlag. When enabled, it stops the daemon after the command closes
// its client, and stops even when ctx ended with the command, as Ctrl-C does.
// It reports a failure as a warning on out and leaves the command's result
// unchanged.
func StopOnExit(ctx context.Context, out *output.Printer, enabled bool) func() {
	return func() {
		if !enabled {
			return
		}
		// Stop after the command's context ends too, but do not wait forever.
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopTimeout)
		defer cancel()
		if err := Stop(stopCtx); err != nil {
			out.Mark(output.Warning, "the modlock daemon did not stop: "+err.Error())
		}
	}
}

// Connect connects to this PC's daemon of the release version, starting it from
// this executable when needed.
func Connect(ctx context.Context, version string) (*daemon.Client, error) {
	// Find the state directory and this executable.
	dir, err := daemon.Dir()
	if err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, errors.Wrap(err, "find the modlock executable")
	}

	// Connect, starting the daemon with its log beside its state.
	return daemon.Connect(ctx, dir, version, func(ctx context.Context) error {
		return daemon.Start(ctx, exe, []string{"daemon"}, filepath.Join(dir, "daemon.log"))
	})
}

// newPeer constructs the daemon's peer in dir, signaling at origin with the
// sign-in modlock login saves, which the peer watches.
func newPeer(dir, origin string) (*peernet.Service, error) {
	sessionFile, err := account.SessionFile()
	if err != nil {
		return nil, err
	}
	return peernet.NewService(origin, filepath.Join(dir, "peer.pem"), peernet.SavedSignIn{Path: sessionFile, Origin: origin}), nil
}

// runPeer runs peer until ctx ends, logging why it stopped early. The daemon
// keeps serving its other services without it.
func runPeer(ctx context.Context, le *logrus.Entry, peer *peernet.Service) {
	if err := peer.Run(ctx, le); err != nil && ctx.Err() == nil {
		le.WithError(err).Warn("the peer stopped")
	}
}

// runSpace opens the Space at path and serves its LFS objects until ctx
// ends, logging why it stopped early. The daemon keeps serving its other
// services without it.
func runSpace(ctx context.Context, le *logrus.Entry, path string, objects *lfs.Server) {
	// Open the Space.
	sp, err := space.Open(ctx, le, path)
	if err != nil {
		objects.Fail(err)
	} else {
		defer sp.Release()
		err = objects.Serve(ctx, le, sp)
	}

	// Report a failure that was not the daemon stopping.
	if err != nil && ctx.Err() == nil {
		le.WithError(err).Warn("the mod store stopped")
	}
}

// admissionText says where peer stands with its signaling service.
func admissionText(peer *peernet.GetPeerResponse) string {
	switch peer.GetAdmission() {
	case peernet.AdmissionState_ADMISSION_STATE_ADMITTED:
		return "signed in as " + peer.GetAccount() + " at " + peer.GetOrigin()
	case peernet.AdmissionState_ADMISSION_STATE_CONNECTING:
		if peer.GetError() != "" {
			return "reconnecting to " + peer.GetOrigin() + ": " + peer.GetError()
		}
		return "connecting to " + peer.GetOrigin()
	case peernet.AdmissionState_ADMISSION_STATE_REFUSED:
		return "signed out of " + peer.GetOrigin() + "; sign in again with modlock login"
	default:
		return "signed out; sign in to " + peer.GetOrigin() + " with modlock login"
	}
}
