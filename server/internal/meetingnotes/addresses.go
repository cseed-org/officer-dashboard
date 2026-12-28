package meetingnotes

import (
	"regexp"
	"strings"
)

var (
	markdownLinkRE = regexp.MustCompile(`\[([^\]]*)\]\([^)\s]*\)`)
	// addressRE ends before the punctuation of the sentence around it.
	addressRE = regexp.MustCompile(`(?i)\b(?:[a-z][a-z0-9+.-]*://|www\.)[^\s<>"]*[^\s<>"'().,;:!?\]]`)
	// The dashboard shows these as links too (web/src/ui/richtext/markdown.ts). Two letters at the
	// end count in small letters only: "the room.We" is a missing space.
	domainRE = regexp.MustCompile(`^(?:[\p{L}\p{N}-]+\.)+\p{L}{2,}(?::\d+)?[/?#]\S*$|` +
		`(?i:^(?:[\p{L}\p{N}-]+\.)+(?:aero|app|asia|biz|com|coop|dev|edu|gov|info|museum|name|net|org|pro|shop|web|xxx)$)|` +
		`^(?:[a-z0-9-]*[a-z][a-z0-9-]*\.)+[a-z]{2}$`)
	emptyRE = regexp.MustCompile(`\(\s*\)|\[\s*\]|<\s*>`)
	looseRE = regexp.MustCompile(`\s+([.,;:!?)])`)
)

// WithoutAddresses takes web addresses out of a line of text and keeps the words around them. A
// Markdown link keeps its words, and an email address stays.
func WithoutAddresses(s string) string {
	s = OneLine(s)
	out := addressRE.ReplaceAllString(markdownLinkRE.ReplaceAllString(s, "$1"), "")
	words := strings.Fields(out)
	for n, w := range words {
		if core := strings.Trim(w, `()<>[]{}"'.,;:!?“”‘’`); domainRE.MatchString(core) {
			words[n] = strings.Replace(w, core, "", 1)
		}
	}
	if out = strings.Join(words, " "); out == s {
		return s
	}
	return OneLine(looseRE.ReplaceAllString(emptyRE.ReplaceAllString(out, ""), "$1"))
}
