package meetingnotes

import (
	"regexp"
	"strings"
)

var (
	markdownLinkRE = regexp.MustCompile(`\[([^\]]*)\]\([^)\s]*\)`)
	// addressRE ends before the punctuation of the sentence around it.
	addressRE  = regexp.MustCompile(`(?i)\b(?:[a-z][a-z0-9+.-]*://|www\.)[^\s<>"]*[^\s<>"'().,;:!?\]]`)
	relativeRE = regexp.MustCompile(`^//(?:[\p{L}\p{N}-]+\.)+[\p{L}\p{N}-]+(?::\d+)?(?:[/?#]\S*)?$`)
	// Bare domains use the default endings of linkify-it in web/src/ui/richtext/markdown.ts.
	// Keep standalone Markdown filenames even though .md is also a country domain.
	markdownFileRE = regexp.MustCompile(`(?i)^[^.]+\.md$`)
	// A path, query or fragment already identifies an address regardless of the ending.
	domainRE = regexp.MustCompile(`(?i)^(?:[\p{L}\p{N}-]+\.)+(?:\p{L}{2,}(?::\d+)?[/?#]\S*|(?:` +
		`a[cdefgilmnoqrstuwxz]|b[abdefghijmnorstvwyz]|c[acdfghiklmnoruvwxyz]|d[ejkmoz]|` +
		`e[cegrstu]|f[ijkmor]|g[abdefghilmnpqrstuwy]|h[kmnrtu]|i[delmnoqrst]|j[emop]|` +
		`k[eghimnprwyz]|l[abcikrstuvy]|m[acdeghklmnopqrstuvwxyz]|n[acefgilopruz]|om|` +
		`p[aefghklmnrstwy]|qa|r[eosuw]|s[abcdeghijklmnortuvxyz]|t[cdfghjklmnortvwz]|` +
		`u[agksyz]|v[aceginu]|w[fs]|y[et]|z[amw]|рф|` +
		`aero|asia|biz|com|coop|edu|gov|info|museum|name|net|org|pro|shop|web|xxx|xn--[a-z0-9-]{1,59})` +
		`(?::\d+)?(?:[/?#]\S*)?)$`)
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
		core := strings.Trim(w, `()<>[]{}"'.,;:!?“”‘’`)
		if relativeRE.MatchString(core) || domainRE.MatchString(core) && !markdownFileRE.MatchString(core) {
			words[n] = strings.Replace(w, core, "", 1)
		}
	}
	if out = strings.Join(words, " "); out == s {
		return s
	}
	return OneLine(looseRE.ReplaceAllString(emptyRE.ReplaceAllString(out, ""), "$1"))
}
