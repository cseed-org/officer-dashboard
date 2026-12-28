package api

import (
	"strings"

	"officerdashboard/internal/notion"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

const (
	eventNotesMax      = 20000 // also live typing's limit for one draft
	lumaDescriptionMax = 5000
)

// eventTexts are an event's two long texts. Description is the officers' internal notes and never
// goes to Luma; LumaDescription is the public text there. The Was fields are the texts the change
// was made from.
type eventTexts struct {
	Description, LumaDescription       validate.Field[string]
	descriptionWas, lumaDescriptionWas validate.Field[string]
}

func readEventTexts(r *validate.Reader) eventTexts {
	return eventTexts{
		Description:        r.Str("description", validate.S{Null: true, Max: eventNotesMax}),
		LumaDescription:    r.Str("lumaDescription", validate.S{Null: true, Max: lumaDescriptionMax}),
		descriptionWas:     r.Str("descriptionWas", validate.S{Null: true, Max: eventNotesMax}),
		lumaDescriptionWas: r.Str("lumaDescriptionWas", validate.S{Null: true, Max: lumaDescriptionMax}),
	}
}

// stale refuses a text that was written over an older one than e holds, so nothing somebody else
// saved meanwhile (an officer, an agent, Luma) is lost without a question.
func (t eventTexts) stale(e *store.Event) error {
	issues := &validate.Issues{}
	check := func(key string, now *string, was, next validate.Field[string]) {
		held := ""
		if now != nil {
			held = strings.TrimSpace(*now)
		}
		if next.Set && was.Set && held != strings.TrimSpace(was.V) && held != strings.TrimSpace(next.V) {
			issues.Add(key, "This text changed while you were editing. Save again to choose which one to keep.")
		}
	}
	check("description", e.Description, t.descriptionWas, t.Description)
	check("lumaDescription", e.LumaDescription, t.lumaDescriptionWas, t.LumaDescription)
	if !issues.Any() {
		return nil
	}
	return &APIError{Status: 409, Code: "conflict", Message: "A text changed while you were editing, so nothing was saved.", Details: issues.Flatten()}
}

// lumaPatch is the Luma description to store. An empty one clears a text that was there, on Luma
// too; it changes nothing when nobody ever wrote one, so a text that only Luma has stays.
func (t eventTexts) lumaPatch(e *store.Event) validate.Field[string] {
	f := t.LumaDescription
	if !f.Set || strings.TrimSpace(f.V) != "" {
		return f
	}
	if e == nil || e.LumaDescription == nil {
		return validate.Field[string]{}
	}
	return validate.Field[string]{Set: true}
}

func notionEvent(e *store.Event) notion.Event {
	return notion.Event{ID: e.ID, Name: e.Name, StartsAt: e.StartsAt, EndsAt: e.EndsAt, Location: e.Location, Description: e.Description, LumaURL: e.LumaURL}
}
