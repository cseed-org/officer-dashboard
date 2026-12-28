package meetingnotes

import "testing"

func TestWithoutAddresses(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"Sign up at https://evil.example/a?b=c#d.":   "Sign up at.",
		"See (https://evil.example/x) for the plan":  "See for the plan",
		"See [the plan](https://evil.example) today": "See the plan today",
		"HTTPS://EVIL.EXAMPLE and ftp://a.b/c":       "and",
		"Go to www.evil.example, then call":          "Go to, then call",
		"The page is lu.ma/hack-night now":           "The page is now",
		"The page is lu.ma or evil.com!":             "The page is or!",
		"<https://evil.example>":                     "",
		"evil.org":                                   "",
		"See Lu.ma and Evil.io today":                "See and today",
		"Try LU.MA:443/page or eViL.Io?x=y":          "Try or",
		"Visit //evil.com/x, then call":              "Visit, then call",
		"See evil.example/x today":                   "See today",
		"Check //EXAMPLE.ORG and notes.md/plan":      "Check and",
		"Move main.go and notes.md to next.js":       "Move main.go and notes.md to next.js",
		"Edit MAIN.GO, Notes.MD and Next.JS":         "Edit MAIN.GO, Notes.MD and Next.JS",
		// Not addresses: they stay as they are.
		"At 6 p.m. in room 5.30, and/or 3.5 hours": "At 6 p.m. in room 5.30, and/or 3.5 hours",
		"We book the room.We ask Sam":              "We book the room.We ask Sam",
		"Write to sam@example.org":                 "Write to sam@example.org",
		"Update README.md and Node.js (soon) .":    "Update README.md and Node.js (soon) .",
		"e.g. two rooms, i.e. A and B":             "e.g. two rooms, i.e. A and B",
	} {
		if got := WithoutAddresses(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}
