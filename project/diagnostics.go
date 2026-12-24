package project

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/paralin/modlock/cli"
	"github.com/pkg/errors"
)

// CheckError is a build that failed on problems in the sources. Diagnostics
// locates each problem the checks and compilers reported.
type CheckError struct {
	// Err describes the failure in one line.
	Err error
	// Diagnostics lists the problems.
	Diagnostics []*cli.Diagnostic
}

// Error returns the one-line description.
func (e *CheckError) Error() string {
	return e.Err.Error()
}

// Unwrap returns the one-line description's error.
func (e *CheckError) Unwrap() error {
	return e.Err
}

// typeErrors is the failure of a mod whose type check reported found.
func typeErrors(found []*cli.Diagnostic) error {
	return &CheckError{Err: errors.New("the mod has type errors"), Diagnostics: found}
}

// unbundled is the failure of a script whose bundler reported found.
func unbundled(found []*cli.Diagnostic) error {
	return &CheckError{Err: errors.New("the mod does not bundle"), Diagnostics: found}
}

// tsgoLine matches a tsgo diagnostic printed with --pretty false,
// path(line,column): error TS1234: message, and the indented lines that
// continue it.
var tsgoLine = regexp.MustCompile(`(?m)^(?P<file>.+)\((?P<line>\d+),(?P<column>\d+)\): (?:error|warning) (?P<code>TS\d+): (?P<message>.*(?:\n .*)*)$`)

// goLine matches a go vet or go build diagnostic: path.go:line:column: message,
// with the column optional and vet's own prefix allowed.
var goLine = regexp.MustCompile(`(?m)^(?:vet: )?(?P<file>.+\.go):(?P<line>\d+)(?::(?P<column>\d+))?: (?P<message>.*)$`)

// luauLine matches a luau-analyze diagnostic: path(line,column): Kind: message.
var luauLine = regexp.MustCompile(`(?m)^(?P<file>.+)\((?P<line>\d+),(?P<column>\d+)\): (?P<code>\w+): (?P<message>.*)$`)

// indent matches the start of a line that continues a message.
var indent = regexp.MustCompile(`\n +`)

// tsgoDiagnostics reads tsgo's output from a check of the project in dir.
func tsgoDiagnostics(dir string, output []byte) []*cli.Diagnostic {
	return lineDiagnostics(tsgoLine, dir, "tsgo", output)
}

// goDiagnostics reads the output of go vet or go build, run as source in dir.
func goDiagnostics(dir, source string, output []byte) []*cli.Diagnostic {
	return lineDiagnostics(goLine, dir, source, output)
}

// luauDiagnostics reads luau-analyze's output from a check of the project in
// dir.
func luauDiagnostics(dir string, output []byte) []*cli.Diagnostic {
	return lineDiagnostics(luauLine, dir, "luau-analyze", output)
}

// lineDiagnostics reads each diagnostic that pattern, whose groups name its
// parts, finds in the output of the tool source, run in dir.
func lineDiagnostics(pattern *regexp.Regexp, dir, source string, output []byte) []*cli.Diagnostic {
	// Match each line of the output, whichever way the system ends lines.
	var found []*cli.Diagnostic
	text := strings.ReplaceAll(string(output), "\r\n", "\n")
	for _, match := range pattern.FindAllStringSubmatch(text, -1) {
		// part returns the group name, or "" when the pattern has none.
		part := func(name string) string {
			if i := pattern.SubexpIndex(name); i >= 0 {
				return match[i]
			}
			return ""
		}
		found = append(found, &cli.Diagnostic{
			File:    absolute(dir, part("file")),
			Line:    number(part("line")),
			Column:  number(part("column")),
			Message: indent.ReplaceAllString(part("message"), "\n"),
			Source:  source,
			Code:    part("code"),
		})
	}
	return found
}

// esbuildDiagnostics converts esbuild's messages for a build in dir.
func esbuildDiagnostics(dir string, messages []api.Message) []*cli.Diagnostic {
	found := make([]*cli.Diagnostic, 0, len(messages))
	for _, message := range messages {
		diagnostic := &cli.Diagnostic{Message: message.Text, Source: "esbuild"}
		if location := message.Location; location != nil {
			diagnostic.File = absolute(dir, location.File)
			diagnostic.Line = uint32(location.Line)
			diagnostic.Column = uint32(location.Column) + 1
		}
		found = append(found, diagnostic)
	}
	return found
}

// absolute resolves a tool's path against the directory it ran in.
func absolute(dir, path string) string {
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
