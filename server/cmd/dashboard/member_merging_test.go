package main

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The switch is for an emergency, so a misspelled one must not leave merging on without a word.
func TestServeRefusesAnUnknownMemberMerging(t *testing.T) {
	for _, value := range []string{"false", "0", "no", "offf"} {
		var out, errb bytes.Buffer
		env := map[string]string{"DB_PATH": filepath.Join(t.TempDir(), "d.db"), "MEMBER_MERGING": value, "CLOUDFLARE_ACCESS_AUD": "stops here at the latest"}
		if code := run([]string{"serve"}, envOf(env), &out, &errb); code != 1 || !strings.Contains(errb.String(), "MEMBER_MERGING must be on or off") {
			t.Errorf("%q: exit %d: %s", value, code, errb.String())
		}
		if _, err := os.Stat(env["DB_PATH"]); err == nil {
			t.Errorf("%q: the database was opened", value)
		}
	}
}

func TestMemberMergingSetting(t *testing.T) {
	for value, off := range map[string]bool{"": false, "on": false, "ON": false, "off": true, " Off ": true} {
		s, err := loadSettings(flag.NewFlagSet("t", flag.ContinueOnError), nil, envOf(map[string]string{"MEMBER_MERGING": value}))
		if err != nil || s.MemberMergingErr != nil || s.MemberMergingOff != off {
			t.Errorf("%q: off %v, %v %v", value, s.MemberMergingOff, err, s.MemberMergingErr)
		}
	}
}
