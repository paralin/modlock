// Package diagnostic reads the problems that checkers and compilers print, each
// located in the sources.
package diagnostic

import (
	"bufio"
	"bytes"
	"encoding/json"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/paralin/modlock/cli"
)

// tsgoLine matches the first line of a tsgo diagnostic printed with
// --pretty false: path(line,column): error TS1234: message.
var tsgoLine = regexp.MustCompile(`^(?P<file>.+)\((?P<line>\d+),(?P<column>\d+)\): (?:error|warning) (?P<code>TS\d+): (?P<message>.*)$`)

// goLine matches a go vet or go build diagnostic: path.go:line:column: message,
// with the column optional and vet's own prefix allowed.
var goLine = regexp.MustCompile(`^(?:vet: )?(?P<file>.+\.go):(?P<line>\d+)(?::(?P<column>\d+))?: (?P<message>.*)$`)

// luauLine matches a luau-analyze diagnostic: path(line,column): Kind: message.
var luauLine = regexp.MustCompile(`^(?P<file>.+)\((?P<line>\d+),(?P<column>\d+)\): (?P<code>\w+): (?P<message>.*)$`)

// Tsgo reads tsgo's output from a check of the project in dir. Indented lines
// continue the diagnostic above them.
func Tsgo(dir string, output []byte) []*cli.Diagnostic {
	return located(dir, "tsgo", tsgoLine, true, output)
}

// Go reads the output of go vet or go build, run as source in dir.
func Go(dir, source string, output []byte) []*cli.Diagnostic {
	return located(dir, source, goLine, false, output)
}

// Luau reads luau-analyze's output from a check of the project in dir.
func Luau(dir string, output []byte) []*cli.Diagnostic {
	return located(dir, "luau-analyze", luauLine, false, output)
}

// located reads the lines of output, printed by source in dir, that pattern
// matches. Its groups name a diagnostic's fields. With continued, an indented
// line adds to the message above it.
func located(dir, source string, pattern *regexp.Regexp, continued bool, output []byte) []*cli.Diagnostic {
	var found []*cli.Diagnostic
	scanner := bufio.NewScanner(bytes.NewReader(output))
	for scanner.Scan() {
		// A line that locates nothing may continue the last problem.
		line := scanner.Text()
		match := pattern.FindStringSubmatch(line)
		if match == nil {
			if last := len(found) - 1; continued && last >= 0 && strings.HasPrefix(line, " ") {
				found[last].Message += "\n" + strings.TrimSpace(line)
			}
			continue
		}

		// Fill in the fields the pattern names.
		diagnostic := &cli.Diagnostic{Source: source}
		for i, group := range pattern.SubexpNames() {
			switch group {
			case "file":
				diagnostic.File = Absolute(dir, match[i])
			case "line":
				diagnostic.Line = number(match[i])
			case "column":
				diagnostic.Column = number(match[i])
			case "code":
				diagnostic.Code = match[i]
			case "message":
				diagnostic.Message = match[i]
			}
		}
		found = append(found, diagnostic)
	}
	return found
}

// Esbuild converts esbuild's messages for a build in dir.
func Esbuild(dir string, messages []api.Message) []*cli.Diagnostic {
	found := make([]*cli.Diagnostic, 0, len(messages))
	for _, message := range messages {
		diagnostic := &cli.Diagnostic{Message: message.Text, Source: "esbuild"}
		if location := message.Location; location != nil {
			diagnostic.File = Absolute(dir, location.File)
			diagnostic.Line = uint32(location.Line)
			diagnostic.Column = uint32(location.Column) + 1
		}
		found = append(found, diagnostic)
	}
	return found
}

// pyrightReport is the part of Pyright's --outputjson report that locates
// problems. Lines and characters count from zero.
type pyrightReport struct {
	// GeneralDiagnostics lists each problem with its file, rule and place.
	GeneralDiagnostics []struct {
		File     string `json:"file"`
		Severity string `json:"severity"`
		Message  string `json:"message"`
		Rule     string `json:"rule"`
		Range    struct {
			Start struct {
				Line      uint32 `json:"line"`
				Character uint32 `json:"character"`
			} `json:"start"`
		} `json:"range"`
	} `json:"generalDiagnostics"`
}

// Pyright reads Pyright's JSON report. It leaves out
// informational notes and marks each warning, which does not fail the build.
func Pyright(output []byte) []*cli.Diagnostic {
	// Read the report; output that is not one locates nothing.
	var report pyrightReport
	if json.Unmarshal(output, &report) != nil {
		return nil
	}

	// Keep each warning and error with its place, counted from one.
	var found []*cli.Diagnostic
	for _, d := range report.GeneralDiagnostics {
		if d.Severity == "information" {
			continue
		}
		message := d.Message
		if d.Severity == "warning" {
			message = "warning: " + message
		}
		found = append(found, &cli.Diagnostic{
			File:    d.File,
			Line:    d.Range.Start.Line + 1,
			Column:  d.Range.Start.Character + 1,
			Message: message,
			Source:  "pyright",
			Code:    d.Rule,
		})
	}
	return found
}

// Absolute resolves a tool's path against the directory it ran in.
func Absolute(dir, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(dir, path)
}

// number parses a line or column, zero when absent.
func number(text string) uint32 {
	value, _ := strconv.ParseUint(text, 10, 32)
	return uint32(value)
}
