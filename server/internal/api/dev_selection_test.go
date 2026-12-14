package api

import (
	"go/build"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// CI runs the dev build of this package only for the tests that -run selects: the others
// already ran in the normal build.
func TestCIRunsEveryDevBuildTest(t *testing.T) {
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

	files := func(tags ...string) []string {
		ctx := build.Default
		ctx.BuildTags = tags
		pkg, err := ctx.ImportDir(".", 0)
		if err != nil {
			t.Fatal(err)
		}
		return slices.Concat(pkg.GoFiles, pkg.TestGoFiles, pkg.XTestGoFiles)
	}
	normal := files()
	testFunc := regexp.MustCompile(`(?m)^func ((?:Test|Fuzz|Example)\w*)\(`)
	var shared []string
	for _, name := range files("dev") {
		code, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(normal, name) {
			if strings.Contains(string(code), "DevBuild") {
				shared = append(shared, name)
			}
			continue
		}
		for _, test := range testFunc.FindAllSubmatch(code, -1) {
			if !selected.Match(test[1]) {
				t.Errorf("%s: -run in ci.yml does not select %s", name, test[1])
			}
		}
	}
	slices.Sort(shared)
	// TestCalendarCopyLiveCheckAgainstFake covers orgcal_copy_check.go.
	if want := []string{"dev_selection_test.go", "orgcal_copy_check.go"}; !slices.Equal(shared, want) {
		t.Errorf("files of both builds that mention DevBuild: %v, want %v. Select a test that covers a new one, then list it here", shared, want)
	}
}
