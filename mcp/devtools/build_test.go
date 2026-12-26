package devtools

import (
	"strings"
	"testing"

	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/project"
	"github.com/pkg/errors"
)

// TestBuildError names each problem on a line of JSON. Only a failure without
// one shows the end of what the tools printed.
func TestBuildError(t *testing.T) {
	failed := errors.New("the mod has type errors")
	located := []*cli.Diagnostic{
		{File: "main.ts", Line: 3, Column: 5, Message: `no "x"`, Source: "tsc", Code: "TS2304"},
		{File: "mod.json", Message: "bad slug"},
	}
	long := strings.Repeat("a", maxBuildOutput) + "the end\n"
	for name, test := range map[string]struct {
		err  *buildError
		want string
	}{
		"located": {
			&buildError{err: errors.Wrap(&project.CheckError{Err: failed, Diagnostics: located}, "build"), output: []byte("printed")},
			"the build failed: build: the mod has type errors\n" +
				`{"file":"main.ts","line":3,"column":5,"message":"no \"x\"","source":"tsc","code":"TS2304"}` + "\n" +
				`{"file":"mod.json","message":"bad slug"}`,
		},
		"without problems": {&buildError{err: &project.CheckError{Err: failed}, output: []byte("\nprinted\n")}, "the build failed: the mod has type errors\nprinted"},
		"silent":           {&buildError{err: failed, output: []byte(" \n")}, "the build failed: the mod has type errors"},
		"long":             {&buildError{err: failed, output: []byte(long)}, "the build failed: the mod has type errors\n" + strings.TrimSpace(long[len(long)-maxBuildOutput:])},
	} {
		if got := test.err.Error(); got != test.want {
			t.Errorf("%s: got\n%s\nwant\n%s", name, got, test.want)
		}
	}
}
