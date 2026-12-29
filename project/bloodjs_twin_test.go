package project

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/paralin/modlock/js"
	"github.com/paralin/modlock/project/internal/bloodjsbuild"
	"github.com/paralin/modlock/sandbox"
	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/players"
)

func TestBloodJSAOTTwinHyperlineMods(t *testing.T) {
	if os.Getenv("BLOODJS_ROOT") == "" || os.Getenv("BLOODJS_BIN") == "" {
		t.Skip("set BLOODJS_ROOT and BLOODJS_BIN to run BloodJS AOT twin check")
	}
	modsRoot := os.Getenv("HYPERLINE_MODS_ROOT")
	if modsRoot == "" {
		t.Skip("set HYPERLINE_MODS_ROOT to run Hyperline mod twin checks")
	}
	mods := []string{"showcase", "chessmaster"}
	if only := os.Getenv("BLOODJS_TEST_MODS"); only != "" {
		mods = filepath.SplitList(only)
	}

	ctx := context.Background()
	library := os.Getenv("MODLOCK_LIBRARY")
	if library == "" {
		var err error
		library, err = js.Library(ctx)
		if err != nil {
			t.Fatalf("js.Library: %v", err)
		}
	}

	for _, name := range mods {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(modsRoot, name)
			p, err := Open(dir)
			if err != nil {
				t.Fatalf("Open(%s): %v", dir, err)
			}
			var out bytes.Buffer
			bundle, _, err := p.bundleRelease(ctx, library, p.scriptEntry(), &out)
			if err != nil {
				out.Reset()
				bundle, _, err = p.bundleMainDev(library, &out)
				if err != nil {
					t.Fatalf("bundleMainDev(%s): %v\n%s", name, err, out.String())
				}
			}

			start := time.Now()
			wasmBytes, err := bloodjsbuild.Compile(ctx, bundle, bloodjsbuild.Options{}, &out)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("bloodjsbuild.Compile(%s): %v\n%s", name, err, out.String())
			}

			var gz bytes.Buffer
			gw := gzip.NewWriter(&gz)
			_, _ = gw.Write(wasmBytes)
			_ = gw.Close()
			t.Logf("%s: built in %v, raw=%.2f MB, gzip=%.2f MB",
				name, elapsed.Round(time.Millisecond),
				float64(len(wasmBytes))/1024/1024,
				float64(gz.Len())/1024/1024)

			if err := p.checkTwin(ctx, &out, wasmBytes, bundle); err != nil {
				t.Fatalf("checkTwin(%s) failed: %v\n%s", name, err, out.String())
			}
			t.Logf("%s twin check: %s", name, out.String())

			if os.Getenv("BLOODJS_BENCH") == "1" {
				qjsMod, err := p.quickJS(ctx)
				if err != nil {
					t.Fatalf("quickJS: %v", err)
				}
				world := p.Manifest.GetMap()
				if world == "" {
					world = defaultMap
				}
				qjsMed, qjsP99 := benchMod(t, ctx, qjsMod, bundle, world, 12, 300)
				aotMed, aotP99 := benchMod(t, ctx, wasmBytes, nil, world, 12, 300)
				t.Logf("%s eventbench (12 players, push): QuickJS median=%v p99=%v | BloodJS-AOT median=%v p99=%v (ratio=%.2fx)",
					name, qjsMed, qjsP99, aotMed, aotP99, float64(qjsMed)/float64(aotMed))
			}
		})
	}
}

func benchMod(t *testing.T, ctx context.Context, module, source []byte, world string, playerCount, frames int) (median, p99 time.Duration) {
	t.Helper()
	roster := &players.PlayersResponse{}
	for slot := int32(0); slot < int32(playerCount); slot++ {
		roster.Players = append(roster.Players, &players.Connection{
			Player:  slot,
			Name:    fmt.Sprintf("p%d", slot),
			SteamId: 76561198000000000 + uint64(slot),
		})
	}
	playersData, _ := roster.MarshalVT()
	mod, err := sandbox.Load(ctx, module, sandbox.Options{
		Calls: func(call *wasm.Call) *wasm.Reply {
			if call.GetMethod() == "Players" {
				return &wasm.Reply{Response: playersData}
			}
			return &wasm.Reply{}
		},
	})
	if err != nil {
		t.Fatalf("sandbox.Load: %v", err)
	}
	defer mod.Close(ctx)
	if err := mod.Deliver(ctx, "Start", &wasm.StartEvent{Source: source}, &wasm.StartResult{}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	_ = mod.Deliver(ctx, "PlayersChanged", &players.PlayersChangedEvent{Players: roster.Players}, nil)
	if err := mod.Deliver(ctx, "World", &wasm.WorldEvent{Map: world}, nil); err != nil {
		t.Fatalf("World: %v", err)
	}
	for tick := 1; tick <= 60; tick++ {
		if err := mod.Deliver(ctx, "Frame", &wasm.FrameEvent{Tick: uint64(tick), TimeSeconds: float64(tick) / 64}, nil); err != nil {
			t.Fatalf("warmup Frame %d: %v", tick, err)
		}
	}
	took := make([]time.Duration, frames)
	for i := range took {
		at := time.Now()
		if err := mod.Deliver(ctx, "Frame", &wasm.FrameEvent{Tick: uint64(61 + i), TimeSeconds: float64(61+i) / 64}, nil); err != nil {
			t.Fatalf("Frame %d: %v", i, err)
		}
		took[i] = time.Since(at)
	}
	sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
	return took[len(took)/2], took[len(took)*99/100]
}
