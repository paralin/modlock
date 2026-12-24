package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/paralin/modlock/internal/release"
	"github.com/paralin/modlock/publish"
)

// TestGivenSession checks that --session-file - reads standard input, and that
// an error never repeats what it read.
func TestGivenSession(t *testing.T) {
	session, err := givenSession("-", strings.NewReader(`{"origin":"https://example.com","token":"secret","expiresAt":"5"}`))
	if err != nil || session.GetToken() != "secret" || session.GetExpiresAt() != 5 {
		t.Fatalf("standard input gave %v: %v", session, err)
	}
	if session, err := givenSession("", nil); session != nil || err != nil {
		t.Errorf("no flag gave %v: %v", session, err)
	}
	for _, input := range []string{"", "{}", `{"token":"secret"`} {
		if _, err := givenSession("-", strings.NewReader(input)); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%q gave %v, want an error without its content", input, err)
		}
	}
}

// TestDescribeRelease checks that an upload names the mod's page on the service
// it went to and the service's warnings, and that each review state reads as
// what became of the release.
func TestDescribeRelease(t *testing.T) {
	// Name the page and the warnings.
	approved := publish.ReviewState_REVIEW_STATE_APPROVED
	describe := func(prerelease bool, recorded *publish.Release) (string, error) {
		var printed bytes.Buffer
		done := &release.Outcome{Slug: "zombie-tag", Name: "zombie-tag 1.0.0", Release: recorded}
		err := describeRelease(&printer{stdout: &printed}, "https://service.test/", done, prerelease)
		return printed.String(), err
	}
	printed, err := describe(false, &publish.Release{Warnings: []string{"Rebuild it."}})
	want := "uploaded zombie-tag 1.0.0; open it at https://service.test/creators/mods/zombie-tag\nwarning: Rebuild it.\n" +
		"published zombie-tag 1.0.0; it appears once a reviewer approves it\n"
	if err != nil || printed != want {
		t.Errorf("printed %q, %v; want %q", printed, err, want)
	}

	// Say what became of each release.
	for _, c := range []struct {
		prerelease bool
		recorded   *publish.Release
		want       string
	}{
		{false, &publish.Release{ReviewState: approved}, "players can install it now"},
		{false, &publish.Release{ReviewState: publish.ReviewState_REVIEW_STATE_APPROVED_FOR_SERVERS}, "it plays on hyperline.gg's game servers now"},
		{false, &publish.Release{ReviewState: publish.ReviewState_REVIEW_STATE_REJECTED, ReviewNote: "no"}, "was rejected: no"},
		{true, &publish.Release{ReviewState: approved, Prerelease: true}, "as the prerelease"},
		{true, &publish.Release{ReviewState: approved}, "was published as a release"},
	} {
		printed, err := describe(c.prerelease, c.recorded)
		if err != nil {
			printed += err.Error()
		}
		if !strings.Contains(printed, c.want) {
			t.Errorf("%v read as %q, want %q", c.recorded, printed, c.want)
		}
	}
}
