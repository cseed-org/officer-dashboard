package meetingnotes

import (
	"strings"
	"testing"
	"time"
)

var (
	dec26 = time.Date(2026, 12, 26, 11, 0, 0, 0, time.UTC)
	never = func(string) bool { return false }
)

func part(id, title string) string {
	return Part(title, "https://club.example"+Path(id), dec26, dec26, []Item{{Kind: "decision", Certainty: "decided", Text: "Moved to Friday"}})
}

func TestPart(t *testing.T) {
	t.Parallel()
	got := Part("Weekly", "https://club.example"+Path("m1"), dec26, dec26, []Item{
		{Kind: "decision", Certainty: "decided", Text: "Friday 6 pm."},
		{Kind: "decision", Certainty: "proposed", Text: "Two rooms"},
		{Kind: "update", Certainty: "decided", Text: "Still looking"},
		{Kind: "task", Certainty: "decided", Text: "Book a room", Owner: "Sam", Due: "Friday"},
		{Kind: "task", Certainty: "unclear", Text: "Call"},
	})
	want := `### Dec 26 · [Weekly](https://club.example/meeting-notes?id=m1)

- Friday 6 pm. (decided)
- Two rooms (proposed)
- Still looking (update)
- Book a room (task, Sam, by Friday)
- Call (task, unclear)`
	if got != want {
		t.Errorf("got\n%s", got)
	}
	if got := Part("W", "u", dec26, dec26.AddDate(1, 0, 0), nil); !strings.HasPrefix(got, "### Dec 26, 2026 · ") {
		t.Errorf("another year: %s", got)
	}
}

// What people wrote can't become a heading, a link, a list or a second line.
func TestPartEscapes(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"a\n## Updates\r\n\n### x": `a \#\# Updates \#\#\# x`,
		"[x](javascript:alert(1))": `\[x\](javascript:alert(1))`,
		"<img src=x>":              `\<img src=x\>`,
		"- a":                      `\- a`,
		"12. a":                    `12\. a`,
		"3) a":                     `3\) a`,
		"5.30 pm":                  `5\.30 pm`,
		"---":                      "\\---",
		"``` x":                    "\\`\\`\\` x",
		"a\u2028b":                 "a b",
		`\`:                        `\\`,
	} {
		if got := escape(text); got != want {
			t.Errorf("%q: %q want %q", text, got, want)
		}
	}
	p := Part("](https://evil.example) [", "u", dec26, dec26, []Item{{Kind: "task", Certainty: "decided", Text: "a", Owner: "x\n# y", Due: "`"}})
	if n := len(lines(p)); n != 1 {
		t.Errorf("%d headings in\n%s", n, p)
	}
}

func TestAddAndRemoveGiveTheNotesBack(t *testing.T) {
	t.Parallel()
	for name, notes := range map[string]string{
		"empty":            "",
		"plain":            "Bring cups.\n\nAsk Ava.",
		"a heading first":  "# Plan\n\ntext",
		"a small heading":  "#### Plan\n\ntext",
		"a list":           "- one\n- two",
		"a divider inside": "one\n\n---\n\ntwo",
		"updates below":    "Intro\n\n## Updates\n\nTyped by hand",
		"code":             "```\n## Updates\n```\n\nafter",
		"an open fence":    "~~~\n## Updates\ntext",
		"windows":          "one\r\n\r\ntwo",
	} {
		one := Add(notes, part("m1", "One"), never)
		if got, ok := Find(one, "m1"); !ok || Sum(got) != Sum(part("m1", "One")) {
			t.Errorf("%s: found %v %q in\n%s", name, ok, got, one)
		}
		two := Add(one, part("m2", "Two"), never)
		if strings.Index(two, "id=m2") > strings.Index(two, "id=m1") {
			t.Errorf("%s: the newest isn't on top:\n%s", name, two)
		}
		if got := Remove(Remove(two, "m1"), "m2"); got != notes {
			t.Errorf("%s: %q want %q", name, got, notes)
		}
		if got := Remove(two, "m2"); got != one {
			t.Errorf("%s without the second: %q want %q", name, got, one)
		}
		if got := Without(two); got != notes {
			t.Errorf("%s without any: %q want %q", name, got, notes)
		}
		if got := Remove(notes, "m1"); got != notes {
			t.Errorf("%s: a part that isn't there: %q", name, got)
		}
	}
}

func TestAddKeepsMeetingsInOrder(t *testing.T) {
	t.Parallel()
	notes := Add("Old text", part("newest", "N"), never)
	notes = Add(notes, part("middle", "M"), func(id string) bool { return id == "newest" })
	notes = Add(notes, part("oldest", "O"), func(id string) bool { return id != "oldest" })
	n, m, o, old := strings.Index(notes, "id=newest"), strings.Index(notes, "id=middle"), strings.Index(notes, "id=oldest"), strings.Index(notes, "Old text")
	if n <= 0 || m <= n || o <= m || old <= o {
		t.Errorf("%d %d %d %d\n%s", n, m, o, old, notes)
	}
	if strings.Count(notes, "## Updates\n") != 1 || strings.Count(notes, "---") != 1 {
		t.Errorf("one heading and one divider:\n%s", notes)
	}
}

// Text an officer wrote around the parts is theirs: only what stands in the part goes.
func TestRemoveLeavesOfficersText(t *testing.T) {
	t.Parallel()
	notes := "## Updates\n\nRead these first.\n\n" + part("m1", "One") + "\n\n#### Detail\n\nmore\n\n### By hand\n\nkeep\n\n## Plan\n\nkeep too"
	if got, _ := Find(notes, "m1"); !strings.HasSuffix(got, "#### Detail\n\nmore") {
		t.Errorf("the part as it reads now: %q", got)
	}
	want := "## Updates\n\nRead these first.\n\n### By hand\n\nkeep\n\n## Plan\n\nkeep too"
	if got := Remove(notes, "m1"); got != want {
		t.Errorf("%q", got)
	}
}

// A part that somebody pasted a second time goes with the first, and counts as edited once either is.
func TestCopiesOfAPart(t *testing.T) {
	t.Parallel()
	p := part("m1", "One")
	notes := Add("Old text", p, never) + "\n\n" + p + "\n\n## Plan\n\nkeep"
	if !Intact(notes, "m1", Sum(p)) {
		t.Error("two whole copies count as edited")
	}
	at := strings.LastIndex(notes, "Friday")
	if Intact(notes[:at]+"Monday"+notes[at+len("Friday"):], "m1", Sum(p)) {
		t.Error("an edit of the second copy isn't seen")
	}
	if got := Remove(notes, "m1"); got != "Old text\n\n## Plan\n\nkeep" {
		t.Errorf("left: %q", got)
	}
}

func TestSumSeesEditsOnly(t *testing.T) {
	t.Parallel()
	p := part("m1", "Q&A (all) 1.5")
	if Sum(strings.ReplaceAll(p, `\`, "")) != Sum(p) || Sum(strings.ReplaceAll(p, "\n\n", "\n")+"\n") != Sum(p) {
		t.Error("the editor's own spelling counts as an edit")
	}
	if Sum(strings.Replace(p, "Friday", "Monday", 1)) == Sum(p) {
		t.Error("an edit isn't seen")
	}
}
