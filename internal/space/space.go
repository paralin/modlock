// Package space holds a PC's local Space: a World on a database in the
// daemon's directory. Modlock keeps game files there as UnixFS objects, which
// store each file as content-addressed blocks.
package space

import (
	"context"
	"path/filepath"
	"slices"

	"github.com/aperturerobotics/controllerbus/bus"
	"github.com/aperturerobotics/controllerbus/controller/loader"
	"github.com/aperturerobotics/controllerbus/controller/resolver"
	"github.com/pkg/errors"
	"github.com/s4wave/spacewave/db/bucket"
	db_core "github.com/s4wave/spacewave/db/core"
	node_controller "github.com/s4wave/spacewave/db/node/controller"
	unixfs_world "github.com/s4wave/spacewave/db/unixfs/world"
	"github.com/s4wave/spacewave/db/volume"
	volume_controller "github.com/s4wave/spacewave/db/volume/controller"
	volume_s4db "github.com/s4wave/spacewave/db/volume/s4db"
	"github.com/s4wave/spacewave/db/world"
	world_block_engine "github.com/s4wave/spacewave/db/world/block/engine"
	"github.com/s4wave/spacewave/net/peer"
	"github.com/sirupsen/logrus"
)

// Identifiers of the Space's volume, bucket and World on its own bus.
const (
	volumeID = "modlock"
	bucketID = "modlock"
	engineID = "modlock"
)

// fsType is the kind of UnixFS object the Space creates.
const fsType = unixfs_world.FSType_FSType_FS_NODE

// Space is an open local Space. Release it after every handle it opened.
type Space struct {
	// le logs the Space's objects.
	le *logrus.Entry
	// ws reads and writes the World.
	ws world.WorldState
	// sender is the volume's peer, which signs the Space's changes.
	sender peer.ID
	// release unwinds the bus's controllers in reverse order.
	release []func()
}

// Open opens the Space in the database at path, creating it when absent. Only
// one process may open path at a time; the daemon's lock ensures it.
func Open(ctx context.Context, le *logrus.Entry, path string) (_ *Space, rerr error) {
	// Tie the bus to the Space's lifetime.
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &Space{le: le, release: []func(){cancel}}
	defer func() {
		if rerr != nil {
			s.Release()
		}
	}()

	// Open the database and the World in it.
	b, sr, err := db_core.NewCoreBus(ctx, le)
	if err != nil {
		return nil, err
	}
	sr.AddFactory(world_block_engine.NewFactory(b))
	if err := s.openVolume(ctx, b, path); err != nil {
		return nil, err
	}
	if err := s.openWorld(ctx, b); err != nil {
		return nil, err
	}
	return s, nil
}

// openVolume opens the database at path as a volume, with the bucket that
// keeps the World's blocks. The volume keeps its own key, which names the
// writer of each change.
func (s *Space) openVolume(ctx context.Context, b bus.Bus, path string) error {
	// Open the database.
	ctrl, _, volumeRef, err := loader.WaitExecControllerRunningTyped[volume.Controller](ctx, b,
		resolver.NewLoadControllerWithConfig(&volume_s4db.Config{
			Path:         path,
			VolumeConfig: &volume_controller.Config{VolumeIdAlias: []string{volumeID}},
		}), nil)
	if err != nil {
		return errors.Wrap(err, "open the Space's database")
	}
	s.release = append(s.release, volumeRef.Release)

	// Expose the volume's stores to the World through a node.
	_, _, nodeRef, err := loader.WaitExecControllerRunning(ctx, b, resolver.NewLoadControllerWithConfig(&node_controller.Config{}), nil)
	if err != nil {
		return err
	}
	s.release = append(s.release, nodeRef.Release)

	// Find the volume's peer.
	vol, err := ctrl.GetVolume(ctx)
	if err != nil {
		return err
	}
	s.sender = vol.GetPeerID()

	// Keep the World's blocks in one bucket.
	conf, err := bucket.NewConfig(bucketID, 1, nil)
	if err != nil {
		return err
	}
	_, err = bucket.ExApplyBucketConfig(ctx, b, bucket.NewApplyBucketConfigToVolume(conf, volumeID))
	return err
}

// openWorld runs the World on the volume's bucket and lets it apply UnixFS
// operations.
func (s *Space) openWorld(ctx context.Context, b bus.Bus) error {
	// Run the World.
	engConf := world_block_engine.NewConfig(engineID, volumeID, bucketID, bucketID, nil, nil, false)
	eng, engRef, err := world.StartEngine(ctx, b, engConf, nil)
	if err != nil {
		return errors.Wrap(err, "start the Space's World")
	}
	s.release = append(s.release, engRef.Release)

	// Apply UnixFS operations to it.
	ops := world.NewLookupOpController("modlock/space/ops", engineID, world.NewSchema(unixfs_world.UnixfsTypes).LookupOp)
	opsRel, err := b.AddController(ctx, ops, nil)
	if err != nil {
		return err
	}
	s.release = append(s.release, opsRel)
	s.ws = world.NewEngineWorldState(eng, true)
	return nil
}

// Release stops the World and closes the database.
func (s *Space) Release() {
	for _, rel := range slices.Backward(s.release) {
		rel()
	}
	s.release = nil
}
