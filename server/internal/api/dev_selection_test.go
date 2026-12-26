package api

import (
	"errors"
	"go/build"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// CI runs the dev build of this package only for the tests that -run selects: the others
// already ran in the normal build.
func TestCIRunsEveryDevBuildTest(t *testing.T) {
	t.Parallel()
	ci, err := os.ReadFile("../../../.github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	run := regexp.MustCompile(`(?m)^ +go test -tags dev -run '(.+)' \./internal/api\r?$`).FindSubmatch(ci)
	if run == nil || !regexp.MustCompile(`(?m)^ +go test -tags dev \./cmd/\.\.\.\r?$`).Match(ci) {
		t.Fatal("ci.yml must run the dev build of ./internal/api with -run, and of all of ./cmd/...")
	}
	selected := regexp.MustCompile(string(run[1]))
	if !selected.MatchString("TestP2AnonymousRouteMatrix") {
		t.Error("the dev build has more routes: select TestP2AnonymousRouteMatrix")
	}

	normal, dev := build.Default, build.Default
	dev.BuildTags = []string{"dev"}
	testFunc := regexp.MustCompile(`(?m)^func ((?:Test|Fuzz|Example)[^(]*)\(`)
	var tests, shared []string
	err = filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == filepath.Join("../..", "cmd") {
			return fs.SkipDir
		}
		if filepath.Ext(path) != ".go" {
			return nil
		}
		dir, name := filepath.Split(path)
		inNormal, err := normal.MatchFile(dir, name)
		inDev, err2 := dev.MatchFile(dir, name)
		code, err3 := os.ReadFile(path)
		if err := errors.Join(err, err2, err3); err != nil || !inDev {
			return err
		}
		inAPI := filepath.Clean(dir) == filepath.Join("../..", "internal/api")
		if inAPI && inNormal && regexp.MustCompile(`DevBuild|/auth/dev`).Match(code) {
			shared = append(shared, name)
		}
		for _, test := range testFunc.FindAllSubmatch(code, -1) {
			if inAPI {
				tests = append(tests, string(test[1]))
			}
			if !inNormal && (!inAPI || !selected.Match(test[1])) {
				t.Errorf("%s: ci.yml does not run %s, which only the dev build has", path, test[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, prefix := range strings.Split(strings.Trim(string(run[1]), "^()"), "|") {
		if !slices.ContainsFunc(tests, func(test string) bool { return strings.HasPrefix(test, prefix) }) {
			t.Errorf("-run in ci.yml: no test starts with %s", prefix)
		}
	}
	// TestMergingIsSwitchedOff covers member_merging.go, TestCalendarCopyLiveCheckAgainstFake orgcal_copy_check.go; server.go has only comments.
	if want := []string{"dev_selection_test.go", "member_merging.go", "member_merging_test.go", "orgcal_copy_check.go", "route_inventory_test.go", "route_need_test.go", "server.go"}; !slices.Equal(shared, want) {
		t.Errorf("files of both builds that mention DevBuild or /auth/dev: %v, want %v. Select a test that covers a new one, then list it here", shared, want)
	}
}
