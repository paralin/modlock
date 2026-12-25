package mod

import (
	"testing"

	playerspb "github.com/paralin/modlock/src/wasm/players"
	settingspb "github.com/paralin/modlock/src/wasm/settings"
)

// TestPlayersAsksUntilTheFirstReport answers from the host until it reports a
// list, then from a copy of that list.
func TestPlayersAsksUntilTheFirstReport(t *testing.T) {
	// Ask before any report.
	h := useHost(t)
	asked := 0
	h.methods["Players"] = func([]byte) (message, error) {
		asked++
		return &playerspb.PlayersResponse{Players: []*Connection{{Player: 4, SteamId: 7}}}, nil
	}
	if players, err := Players(); err != nil || len(players) != 1 || asked != 1 {
		t.Fatalf("listed %v, %v after asking %d times", players, err, asked)
	}

	// Answer from the report, which a caller cannot change.
	report(&Connection{Player: 1, SteamId: 8})
	players, err := Players()
	if err != nil || len(players) != 1 || asked != 1 {
		t.Fatalf("listed %v, %v after asking %d times", players, err, asked)
	}
	players[0] = nil
	if ConnectionOfSteamID(8).GetPlayer() != 1 || ConnectionOfSteamID(7) != nil {
		t.Fatal("the library's own list changed")
	}
}

// TestPlayerNamesOneConnection gives the next player in a slot a Player that
// differs from the one who left.
func TestPlayerNamesOneConnection(t *testing.T) {
	useHost(t)
	report(&Connection{Player: 1, Generation: 1})
	left := PlayerOf(1)
	report(&Connection{Player: 1, Generation: 1, Ready: true})
	if left != PlayerOf(1) {
		t.Fatal("the same connection got another Player")
	}
	report(&Connection{Player: 1, Generation: 2})
	if left == PlayerOf(1) || left.Slot() != 1 {
		t.Fatal("the next player got the Player of the one who left")
	}
}

// TestSettings reads a switch and a number, and refuses text as a number.
func TestSettings(t *testing.T) {
	h := useHost(t)
	values := map[string]string{"hints": "true", "volume": "0.5", "name": "Ada"}
	h.methods["PlayerSetting"] = func(data []byte) (message, error) {
		request := &settingspb.PlayerSettingRequest{}
		if err := request.UnmarshalVT(data); err != nil {
			return nil, err
		}
		return &settingspb.SettingResponse{Value: values[request.GetKey()]}, nil
	}
	if on, err := PlayerOf(0).SettingOn("hints"); err != nil || !on {
		t.Fatalf("the switch reads %v, %v", on, err)
	}
	if volume, err := PlayerOf(0).SettingNumber("volume"); err != nil || volume != 0.5 {
		t.Fatalf("the number reads %v, %v", volume, err)
	}
	if _, err := PlayerOf(0).SettingNumber("name"); err == nil {
		t.Fatal("text was read as a number")
	}
	delete(h.methods, "PlayerSetting")
	if _, err := PlayerOf(0).SettingNumber("volume"); err == nil {
		t.Fatal("a refused read gave a number")
	}
}
