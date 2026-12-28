package api

import (
	"net/url"
	"strings"
	"unicode/utf16"

	"officerdashboard/internal/store"
)

// googleDescriptionMax is how long a description Google Calendar takes, counted in UTF-16 units.
const googleDescriptionMax = 8192

// hideNotes takes club events' notes out of a list for a service token: they are for officers.
func (c *Ctx) hideNotes(list []store.OrgEvent) {
	for i := range list {
		if c.Token != nil && list[i].SourceKind == "event" {
			list[i].Description = ""
		}
	}
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += max(1, utf16.RuneLen(r))
	}
	return n
}

// googleNotes are a club event's notes as its calendar entry shows them: whole, or cut to fit
// Google's limit with a link to the rest. The room kept for the guest list doesn't depend on who
// answered what, so an answer never moves the cut. The Events calendar is locked, so a cut text
// is never read back.
func (s *Server) googleNotes(e store.OrgEvent, people []store.OrgAttendee) string {
	room := googleDescriptionMax - utf16Len(orgBlockMark) - utf16Len(orgBlockLink+s.orgEventDashboardLink(e)) - 100 // the four answers' own words
	for _, p := range people {
		room -= utf16Len(orgPersonLabel(p)) + 2
	}
	if utf16Len(e.Description) <= room {
		return e.Description
	}
	id := strings.TrimPrefix(e.ID, "event-")
	if e.SourceID != nil {
		id = *e.SourceID
	}
	more := "Read all the notes in the dashboard: " + strings.TrimRight(s.cfg.AppURL, "/") + "/events?id=" + url.QueryEscape(id)
	room -= utf16Len(more) + 3 // "…" and the blank line
	if room <= 0 {
		return ""
	}
	return cutText(e.Description, room) + "…\n\n" + more
}

// cutText is the start of s in at most n UTF-16 units, ended at a line or a word when one is near.
func cutText(s string, n int) string {
	end := len(s)
	for i, r := range s {
		if n -= max(1, utf16.RuneLen(r)); n < 0 {
			end = i
			break
		}
	}
	if end == len(s) {
		return s
	}
	cut := s[:end]
	for _, at := range []int{strings.LastIndex(cut, "\n"), strings.LastIndex(cut, " ")} {
		if at > len(cut)*3/4 {
			cut = cut[:at]
			break
		}
	}
	return strings.TrimRight(cut, " \n")
}
