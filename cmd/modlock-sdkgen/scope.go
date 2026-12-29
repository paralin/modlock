package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"strings"

	"github.com/aperturerobotics/protobuf-go-lite/types/descriptorpb"
)

// scopeFile assigns each Host call to the reach PlayerScope enforces.
const scopeFile = "src/wasm/host_scope.txt"

// callPolicy is the schema-derived scope policy of one Host call.
type callPolicy struct {
	method    string
	reach     string // kNone, kPlayers, kServer, kWorld, kMod
	players   string // "player", "players", or ""
	unchecked string // ""
}

// validReaches maps each reach name in host_scope.txt to its C++ enum name.
var validReaches = map[string]string{
	"none":    "kNone",
	"players": "kPlayers",
	"server":  "kServer",
	"world":   "kWorld",
	"mod":     "kMod",
}

// loadScope validates the Host call reaches against the schema and builds
// the ordered policy table for C++ code generation.
func (s *schema) loadScope(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	policies, err := parseScope(data, s.host)
	if err != nil {
		return err
	}
	s.policies = policies
	return nil
}

// parseScope parses host_scope.txt and checks that every Host call has a
// valid reach consistent with its request message's player/players field.
func parseScope(data []byte, host *service) ([]callPolicy, error) {
	methods := map[string]*method{}
	for _, m := range host.methods {
		methods[m.name] = m
	}

	reaches := map[string]string{}
	var current string
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for n := 1; scanner.Scan(); n++ {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		names := trimmed
		if line[0] != ' ' && line[0] != '\t' {
			name, rest, ok := strings.Cut(trimmed, ":")
			cppName, valid := validReaches[name]
			if !ok || !valid {
				return nil, fmt.Errorf("%s:%d: want a reach (none, players, server, world, mod), a colon and its calls", scopeFile, n)
			}
			current = cppName
			names = rest
		} else if current == "" {
			return nil, fmt.Errorf("%s:%d: a continuation line needs a reach above it", scopeFile, n)
		}
		for name := range strings.FieldsSeq(names) {
			if methods[name] == nil {
				return nil, fmt.Errorf("%s:%d: Host has no call %s", scopeFile, n, name)
			}
			if prev, dup := reaches[name]; dup {
				return nil, fmt.Errorf("%s:%d: %s already has reach %s", scopeFile, n, name, prev)
			}
			reaches[name] = current
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}

	// Build the policy table in Host service order and validate each entry
	// against its protobuf request message.
	policies := make([]callPolicy, 0, len(host.methods))
	for _, m := range host.methods {
		reach, ok := reaches[m.name]
		if !ok {
			return nil, fmt.Errorf("%s: Host call %s has no reach", scopeFile, m.name)
		}
		named, err := playerSlotField(m.request)
		if err != nil {
			return nil, fmt.Errorf("%s: Host call %s: %w", scopeFile, m.name, err)
		}
		switch {
		case reach == "kPlayers" && named == "":
			return nil, fmt.Errorf("%s: Host call %s has reach players, but its request has no player or players field", scopeFile, m.name)
		case (reach == "kWorld" || reach == "kMod") && named != "":
			return nil, fmt.Errorf("%s: Host call %s names %s, so its reach cannot be %s", scopeFile, m.name, named, reach)
		}
		policies = append(policies, callPolicy{
			method:  m.name,
			reach:   reach,
			players: named,
		})
	}
	return policies, nil
}

// playerSlotField returns "player" or "players" when msg has an int32 field of
// that name, or "" when it has neither.
func playerSlotField(msg *message) (string, error) {
	if msg == nil {
		return "", nil
	}
	var named string
	for _, f := range msg.fields {
		if (f.name == "player" || f.name == "players") && f.kind == descriptorpb.FieldDescriptorProto_TYPE_INT32 {
			if named != "" {
				return "", fmt.Errorf("request %s names players twice (%s and %s)", msg.name, named, f.name)
			}
			named = f.name
		}
	}
	return named, nil
}
