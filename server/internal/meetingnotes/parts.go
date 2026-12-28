// Package meetingnotes writes a meeting's part into the Markdown notes of an event, finds it there
// again and takes it out (docs/meeting-notes.md). It works on text only.
//
// The parts stand under "## Updates", the latest meeting first, each under a heading that links to its
// meeting. That link is how a part is found again. A part ends at the next heading of its level or
// above, or at a divider; one divides the updates from notes that were there before.
package meetingnotes

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Item is one line of a part. Its texts are plain, not Markdown.
type Item struct{ Kind, Certainty, Text, Owner, Due string }

// Path is the address of a meeting in the dashboard, without the origin.
func Path(id string) string { return "/meeting-notes?id=" + id }

// Part is what a meeting adds to an event's notes. day is when the meeting was, in the club's time
// zone; the heading has its year when that isn't the year of now.
func Part(title, url string, day, now time.Time, items []Item) string {
	format := "Jan 2"
	if day.Year() != now.In(day.Location()).Year() {
		format = "Jan 2, 2006"
	}
	var b strings.Builder
	b.WriteString("### " + day.Format(format) + " · [" + escape(title) + "](" + url + ")\n")
	for _, i := range items {
		b.WriteString("\n- " + escape(i.Text) + " (" + strings.Join(i.details(), ", ") + ")")
	}
	return b.String()
}

func (i Item) details() []string {
	if i.Kind != "task" {
		if i.Certainty == "decided" && i.Kind == "update" {
			return []string{"update"}
		}
		return []string{i.Certainty}
	}
	out := []string{"task"}
	if i.Certainty != "decided" {
		out = append(out, i.Certainty)
	}
	if i.Owner != "" {
		out = append(out, escape(i.Owner))
	}
	if i.Due != "" {
		out = append(out, "by "+escape(i.Due))
	}
	return out
}

// OneLine is s with every run of white space and control characters as one space.
func OneLine(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return r <= ' ' || r == 0x7f || r == 0x85 || r == 0xa0 || r == 0x2028 || r == 0x2029
	}), " ")
}

var markdown = strings.NewReplacer(`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`, "<", `\<`, ">", `\>`, "#", `\#`, "~", `\~`, "|", `\|`, "&", `\&`, "!", `\!`)
var listStart = regexp.MustCompile(`^(\d{0,9})([-+=.)])`)

// escape makes plain text stand in Markdown as itself, on one line.
func escape(s string) string {
	return listStart.ReplaceAllString(markdown.Replace(OneLine(s)), `$1\$2`)
}

// Sum recognizes a part that nobody has edited. The editor may write the same text with other white
// space or escapes, which is no edit.
func Sum(part string) string {
	sum := sha256.Sum256([]byte(OneLine(strings.ReplaceAll(part, `\`, ""))))
	return hex.EncodeToString(sum[:])
}

// line is a line of the notes that ends or starts something. level is the heading's, 0 for a divider.
type line struct {
	start, end int // end is after the line break
	level      int
	text       string
}

var (
	headingRE = regexp.MustCompile(`^ {0,3}(#{1,6})(?:[ \t]+(.*?))?(?:[ \t]+#+)?[ \t]*$`)
	dividerRE = regexp.MustCompile(`^ {0,3}(?:(?:-[ \t]*){3,}|(?:\*[ \t]*){3,}|(?:_[ \t]*){3,})$`)
	fenceRE   = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")
)

// lines lists the headings and dividers outside code blocks.
func lines(notes string) []line {
	var out []line
	fence := ""
	for at := 0; at < len(notes); {
		end := len(notes)
		if n := strings.IndexByte(notes[at:], '\n'); n >= 0 {
			end = at + n + 1
		}
		text := strings.TrimRight(notes[at:end], "\r\n")
		m := fenceRE.FindStringSubmatch(text)
		switch {
		case fence != "":
			if m != nil && m[1][0] == fence[0] && len(m[1]) >= len(fence) && strings.TrimSpace(m[2]) == "" {
				fence = ""
			}
		case m != nil && (m[1][0] == '~' || !strings.Contains(m[2], "`")):
			fence = m[1]
		default:
			if h := headingRE.FindStringSubmatch(text); h != nil {
				out = append(out, line{at, end, len(h[1]), h[2]})
			} else if dividerRE.MatchString(text) {
				out = append(out, line{at, end, 0, ""})
			}
		}
		at = end
	}
	return out
}

func isUpdates(l line) bool {
	return l.level == 2 && strings.EqualFold(strings.TrimSpace(l.text), "updates")
}

var linkRE = regexp.MustCompile(`/meeting-notes\?id=([A-Za-z0-9_.:-]+)`)

// meeting is the ID a part's heading links to, or "".
func (l line) meeting() string {
	if m := linkRE.FindStringSubmatch(l.text); l.level == 3 && m != nil {
		return m[1]
	}
	return ""
}

// partEnd is where the part under ls[n] ends.
func partEnd(notes string, ls []line, n int) int {
	for _, l := range ls[n+1:] {
		if l.level <= 3 {
			return l.start
		}
	}
	return len(notes)
}

// find is where the part of a meeting stands, wherever somebody moved it.
func find(notes, id string) (start, end int, ok bool) {
	ls := lines(notes)
	for n, l := range ls {
		if l.meeting() == id {
			return l.start, partEnd(notes, ls, n), true
		}
	}
	return 0, 0, false
}

// Find is the part of a meeting as it reads now.
func Find(notes, id string) (part string, ok bool) {
	start, end, ok := find(notes, id)
	return strings.TrimSpace(notes[start:end]), ok
}

// Add puts a part under "## Updates", below its introduction and the parts of later meetings. Without that heading, both go
// on top. The rest of the notes stays as it is.
func Add(notes, part string, later func(id string) bool) string {
	ls := lines(notes)
	for n, l := range ls {
		if !isUpdates(l) {
			continue
		}
		at := partEnd(notes, ls, n) // below what somebody wrote right under the heading
		for k := n + 1; k < len(ls) && ls[k].level == 3; k++ {
			if id := ls[k].meeting(); id == "" || !later(id) {
				break
			}
			at = partEnd(notes, ls, k)
			for k+1 < len(ls) && ls[k+1].start < at {
				k++ // smaller headings inside the part
			}
		}
		return join(notes[:at], part, notes[at:])
	}
	head := "## Updates\n\n" + part
	if first := lines(notes); strings.TrimSpace(notes) != "" && (len(first) == 0 || strings.TrimSpace(notes[:first[0].start]) != "" || first[0].level > 3) {
		head += "\n\n---"
	}
	return join("", head, notes)
}

// Intact reports whether the part of a meeting reads as it was written, in every copy of it.
func Intact(notes, id, sum string) bool {
	ls := lines(notes)
	for n, l := range ls {
		if l.meeting() == id && Sum(strings.TrimSpace(notes[l.start:partEnd(notes, ls, n)])) != sum {
			return false
		}
	}
	return true
}

// Without is the notes without any meeting's part, for places that meeting notes don't go to.
func Without(notes string) string {
	for {
		ls := lines(notes)
		n := slices.IndexFunc(ls, func(l line) bool { return l.meeting() != "" })
		if n < 0 {
			return notes
		}
		notes = Remove(notes, ls[n].meeting())
	}
}

// Hidden is an event's stored notes without any meeting's part, for records that outlive a meeting
// that turns private or goes.
func Hidden(notes *string) *string {
	if notes == nil {
		return nil
	}
	left := Without(*notes)
	return &left
}

// Remove takes the part of a meeting out, with every copy of it, and the heading and divider that
// Add made once nothing is left under them.
func Remove(notes, id string) string {
	for {
		start, end, ok := find(notes, id)
		if !ok {
			return notes
		}
		notes = removeAt(notes, start, end)
	}
}

func removeAt(notes string, start, end int) string {
	out := join(notes[:start], "", notes[end:])
	ls := lines(out)
	for n, l := range ls {
		if !isUpdates(l) {
			continue
		}
		next := len(out)
		if n+1 < len(ls) {
			next = ls[n+1].start
		}
		if strings.TrimSpace(out[l.end:next]) != "" || n+1 < len(ls) && ls[n+1].level == 3 {
			return out
		}
		if n+1 < len(ls) && ls[n+1].level == 0 {
			next = ls[n+1].end
		}
		return join(out[:l.start], "", out[next:])
	}
	return out
}

// join puts texts one empty line apart, leaving out empty ones.
func join(parts ...string) string {
	var keep []string
	for _, p := range parts {
		if p = strings.Trim(p, "\r\n"); strings.TrimSpace(p) != "" {
			keep = append(keep, p)
		}
	}
	return strings.Join(keep, "\n\n")
}
