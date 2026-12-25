package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/aperturerobotics/cli"
	"github.com/aperturerobotics/starpc/srpc"
	"github.com/paralin/modlock/internal/daemon"
	"github.com/paralin/modlock/internal/dist/lfs"
	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/internal/space"
	"github.com/paralin/modlock/peernet"
	"github.com/paralin/modlock/publish"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

// daemonIdle is how long the daemon stays up with no modlock process using it.
const daemonIdle = 10 * time.Minute

// daemonCommand runs, shows and stops the background process that holds this
// PC's mod store and peer.
func daemonCommand(out *printer) *cli.Command {
	return &cli.Command{
		Name:  "daemon",
		Usage: "run the background process that holds this PC's mod store; modlock starts it when needed",
		Flags: []cli.Flag{
			&cli.DurationFlag{Name: "idle", Value: daemonIdle, Usage: "stop after this long with no modlock process using it"},
			&cli.StringFlag{Name: "origin", Value: publish.DefaultOrigin, Usage: "the Hyperline service that introduces this PC's peer to others"},
		},
		Action: func(c *cli.Context) error {
			// Find the state directory.
			dir, err := daemon.Dir()
			if err != nil {
				return err
			}

			// Register the PC's peer on the daemon's services.
			peer, err := newPeer(dir, c.String("origin"))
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
			ctx, cancel := context.WithCancel(c.Context)
			defer cancel()
			le := logrus.NewEntry(logrus.StandardLogger())
			err = daemon.Serve(ctx, dir, Version, c.Duration("idle"), mux, func() {
				daemon.Ready()
				go runPeer(ctx, le, peer)
				go runSpace(ctx, le, filepath.Join(dir, "space.s4db"), objects)
			})
			if errors.Is(err, daemon.ErrRunning) {
				out.Print(report.Text("a modlock daemon already runs; modlock daemon status shows it"))
				return nil
			}
			return err
		},
		Subcommands: []*cli.Command{
			{
				Name:  "status",
				Usage: "start the daemon if it is not running and show it",
				Action: func(c *cli.Context) error {
					// Connect, starting the daemon when needed.
					client, err := connectDaemon(c.Context)
					if err != nil {
						return err
					}
					defer client.Close()

					// Show the daemon's process, release and clients.
					status := client.Status()
					out.Print(report.Field("pid", strconv.FormatUint(uint64(status.GetPid()), 10)))
					out.Print(report.Field("release", status.GetVersion()))
					out.Print(report.Field("since", time.UnixMilli(status.GetStartedUnixMs()).Format(time.DateTime)))
					out.Print(report.Field("clients", strconv.FormatUint(uint64(status.GetClients()), 10)))

					// Show its peer and where it stands with signaling.
					peer, err := peernet.NewSRPCPeerNetClient(client.RPC()).GetPeer(c.Context, &peernet.GetPeerRequest{})
					if err != nil {
						return err
					}
					out.Print(report.Field("peer", peer.GetPeerId()))
					out.Print(report.Field("signaling", admissionText(peer)))
					return nil
				},
			},
			{
				Name:      "probe",
				Usage:     "link this PC's peer to another and measure the round trip",
				ArgsUsage: "PEER",
				Action: func(c *cli.Context) error {
					// Read the other peer and connect to the daemon.
					remote := c.Args().First()
					if remote == "" {
						return errors.New("name the other PC's peer, which modlock daemon status shows there")
					}
					client, err := connectDaemon(c.Context)
					if err != nil {
						return err
					}
					defer client.Close()

					// Probe it and show the link.
					probe, err := peernet.NewSRPCPeerNetClient(client.RPC()).Probe(c.Context, &peernet.ProbeRequest{PeerId: remote})
					if err != nil {
						return err
					}
					out.Print(report.Field("round trip", (time.Duration(probe.GetRttUs()) * time.Microsecond).String()))
					return nil
				},
			},
			{
				Name:  "stop",
				Usage: "stop the daemon; the next command that needs it starts it again",
				Action: func(c *cli.Context) error {
					// Find the state directory.
					dir, err := daemon.Dir()
					if err != nil {
						return err
					}

					// A PC that never ran a daemon has no state directory.
					if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
						out.Print(report.Text("no modlock daemon is running"))
						return nil
					}

					// Stop its daemon, if one runs.
					running, err := daemon.Stop(c.Context, dir)
					if err == nil && !running {
						out.Print(report.Text("no modlock daemon is running"))
					}
					return err
				},
			},
		},
	}
}

// connectDaemon connects to this PC's daemon of this release, starting it
// from this executable when needed.
func connectDaemon(ctx context.Context) (*daemon.Client, error) {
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
	return daemon.Connect(ctx, dir, Version, func(ctx context.Context) error {
		return daemon.Start(ctx, exe, []string{"daemon"}, filepath.Join(dir, "daemon.log"))
	})
}

// newPeer constructs the daemon's peer in dir, signaling at origin with the
// sign-in modlock login saves, which the peer watches.
func newPeer(dir, origin string) (*peernet.Service, error) {
	sessionFile, err := hyperlineSessionFile()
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

// lfsAgentName is the git-lfs transfer agent modlock lfs setup configures.
const lfsAgentName = "modlock"

// lfsCommand stores a mod repository's Git LFS objects in this PC's Space.
func lfsCommand(out *printer) *cli.Command {
	return &cli.Command{
		Name:  "lfs",
		Usage: "keep this Git repository's LFS files, such as VPKs, in this PC's mod store",
		Subcommands: []*cli.Command{
			{
				Name:  "setup",
				Usage: "send this repository's LFS files to this PC's mod store instead of the Git remote",
				Action: func(c *cli.Context) error {
					// Point git-lfs at this executable's agent.
					exe, err := os.Executable()
					if err != nil {
						return err
					}
					if _, err := git(c.Context, "lfs", "install", "--local", "--skip-repo"); err != nil {
						return errors.Wrap(err, "install git-lfs in this repository")
					}

					// Run one agent per transfer: every upload writes the same
					// object, so agents in parallel would only retry each other.
					prefix := "lfs.customtransfer." + lfsAgentName + "."
					for _, kv := range [][2]string{
						{"lfs.standalonetransferagent", lfsAgentName},
						{prefix + "path", filepath.Clean(exe)},
						{prefix + "args", "lfs agent"},
						{prefix + "concurrent", "false"},
						{"lfs.sshtransfer", "never"},
					} {
						if _, err := git(c.Context, "config", "--local", kv[0], kv[1]); err != nil {
							return errors.Wrap(err, "set "+kv[0])
						}
					}
					out.Print(report.Note(report.Good, "LFS files go to this PC's mod store; git push sends the remote only their pointers"))
					return nil
				},
			},
			{
				Name:   "agent",
				Usage:  "serve git-lfs transfers on stdin and stdout (git-lfs runs it)",
				Hidden: true,
				Action: func(c *cli.Context) error {
					// git-lfs moves downloads into its own store, so they land
					// on the repository's filesystem.
					tmpDir, err := git(c.Context, "rev-parse", "--path-format=absolute", "--git-path", "lfs/tmp")
					if err != nil {
						return lfs.Refuse(os.Stdin, os.Stdout, err)
					}

					// Serve git-lfs through the daemon.
					client, err := connectDaemon(c.Context)
					if err != nil {
						return lfs.Refuse(os.Stdin, os.Stdout, err)
					}
					defer client.Close()
					return lfs.RunAgent(c.Context, client.RPC(), tmpDir, os.Stdin, os.Stdout)
				},
			},
		},
	}
}

// git runs git with args in the working directory and returns its output.
func git(ctx context.Context, args ...string) (string, error) {
	// Report git's own message when it fails.
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	if err != nil {
		return "", errors.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(stdout)), nil
}
