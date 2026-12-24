package play

import (
	"strings"
	"testing"

	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/output/outputtest"
	"github.com/paralin/modlock/peernet"
)

// TestHostingPausesAndResumes prints a paused hosted session's cause with its
// fix and its resumption, once even when its lobby closes for the same cause,
// and reports both to a program.
func TestHostingPausesAndResumes(t *testing.T) {
	// A person reads the pause and the resumption.
	paused := &peernet.HostEvent{Body: &peernet.HostEvent_Paused{Paused: "you are not signed in to https://hyperline.gg; sign in with modlock login, then host or join again"}}
	resumed := &peernet.HostEvent{Body: &peernet.HostEvent_Paused{}}
	printed, _ := outputtest.Capture(t, func() (string, error) {
		// Show a session hosted by code that pauses and resumes.
		shown := &hostOutput{out: &output.Printer{}, byCode: true}
		shown.show(&peernet.HostEvent{Body: &peernet.HostEvent_JoinCode{JoinCode: "code"}})
		shown.show(paused)
		shown.show(resumed)
		return "", nil
	})
	if !strings.Contains(printed, "hosting paused: you are not signed in to https://hyperline.gg; sign in with modlock login") || !strings.Contains(printed, "hosting resumed") {
		t.Fatalf("printed %q", printed)
	}

	// A lobby that closes for the same sign-out adds no line of its own.
	printed, _ = outputtest.Capture(t, func() (string, error) {
		// Show a lobby whose host signs out.
		shown := &hostOutput{out: &output.Printer{}}
		shown.show(paused)
		shown.show(&peernet.HostEvent{Body: &peernet.HostEvent_Lobby{Lobby: &peernet.LobbyState{State: &peernet.LobbyState_SignedOut{SignedOut: true}}}})
		return "", nil
	})
	if lines := strings.Split(strings.TrimSpace(printed), "\n"); len(lines) != 1 {
		t.Fatalf("printed %q, want only the paused line", lines)
	}

	// A program reads where hosting stands after each.
	printed, _ = outputtest.Capture(t, func() (string, error) {
		// Report the same session as JSON events.
		shown := &hostOutput{out: &output.Printer{JSON: true}}
		shown.show(&peernet.HostEvent{Body: &peernet.HostEvent_JoinCode{JoinCode: "code"}})
		shown.show(paused)
		shown.show(resumed)
		return "", nil
	})
	lines := strings.Split(strings.TrimSpace(printed), "\n")
	if len(lines) != 3 || !strings.Contains(lines[1], `"paused":"you are not signed in`) || strings.Contains(lines[2], "paused") {
		t.Fatalf("reported %q", lines)
	}
}

// TestLobbyKeepsTheJoinCode prints a lobby's page for friends and keeps the
// join code to --host, even when the lobby cannot open.
func TestLobbyKeepsTheJoinCode(t *testing.T) {
	const url = "https://service.test/lobby?lobby=1"
	events := []*peernet.HostEvent{
		{Body: &peernet.HostEvent_JoinCode{JoinCode: "secret-code"}},
		{Body: &peernet.HostEvent_Lobby{Lobby: &peernet.LobbyState{State: &peernet.LobbyState_Refused{Refused: "lobby refused"}}}},
		{Body: &peernet.HostEvent_Lobby{Lobby: &peernet.LobbyState{State: &peernet.LobbyState_Url{Url: url}}}},
	}
	for _, byCode := range []bool{false, true} {
		printed, _ := outputtest.Capture(t, func() (string, error) {
			shown := &hostOutput{out: &output.Printer{}, byCode: byCode}
			for _, event := range events {
				shown.show(event)
			}
			return "", nil
		})
		if strings.Contains(printed, "secret-code") != byCode || strings.Contains(printed, "play with --host") == byCode {
			t.Errorf("with --host %v printed %q", byCode, printed)
		}
		if !strings.Contains(printed, "lobby refused") || !strings.Contains(printed, "friends join from this page in the Hyperline desktop, or run: modlock join "+url) {
			t.Errorf("printed %q", printed)
		}
	}
}
