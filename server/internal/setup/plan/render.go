package plan

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
)

// Report is the dry-run output, rendered as text or JSON.
type Report struct {
	Hostname string   `json:"hostname"`
	DryRun   bool     `json:"dry_run"`
	Actions  []Action `json:"actions"`
}

// WriteText prints one line per action, its details indented below it, then a summary.
func (r Report) WriteText(w io.Writer) error {
	var b strings.Builder
	mode := "preview"
	if r.DryRun {
		mode = "dry run: nothing was changed"
	}
	fmt.Fprintf(&b, "Cloudflare setup for %s (%s)\n\n", r.Hostname, mode)
	res := 0
	for _, a := range r.Actions {
		res = max(res, len(a.Resource))
	}
	for _, a := range r.Actions {
		fmt.Fprintf(&b, "  %-10s  %-*s  %s", a.Kind, res, a.Resource, a.Name)
		if a.ExistingID != "" {
			fmt.Fprintf(&b, "  [%s]", a.ExistingID)
		}
		b.WriteByte('\n')
		for _, d := range a.Detail {
			fmt.Fprintf(&b, "  %-10s  %-*s    - %s\n", "", res, "", d)
		}
	}
	if items := AttentionFrom(r.Actions, true); r.DryRun && len(items) > 0 {
		b.WriteByte('\n')
		WriteAttention(&b, items)
	}
	s := Summary(r.Actions)
	parts := make([]string, 0, len(Kinds))
	for _, k := range Kinds {
		parts = append(parts, fmt.Sprintf("%d %s", s[k], k))
	}
	fmt.Fprintf(&b, "\n%s\n", strings.Join(parts, ", "))
	_, err := io.WriteString(w, b.String())
	return err
}

// Attention is one item a run leaves for the admin: a drift, unknowable or manual plan
// line with its details, which say what was found, what was expected and what to do; or a
// blocker, a manual step or a secret missing on the host.
type Attention struct {
	ID     string // the plan line's ID, when the item is one
	Kind   string
	Title  string
	Detail []string
	// Info marks an item that needs nothing; it is listed under "For information".
	Info bool
}

// AttentionFrom lists the drift, unknowable and manual lines of a plan, in plan order.
// withManual false leaves out the manual lines, for an apply whose plan lists them as
// manual steps already.
func AttentionFrom(actions []Action, withManual bool) []Attention {
	var out []Attention
	for _, a := range actions {
		if a.Kind != Drift && a.Kind != Unknowable && (a.Kind != Manual || !withManual) {
			continue
		}
		out = append(out, AttentionOf(a))
	}
	return out
}

// AttentionOf is one plan line as an attention item.
func AttentionOf(a Action) Attention {
	title := a.Resource + " " + a.Name
	if a.ExistingID != "" {
		title += " [" + a.ExistingID + "]"
	}
	return Attention{ID: a.ID, Kind: string(a.Kind), Title: title, Detail: a.Detail, Info: a.Info}
}

// Without drops the items for plan lines whose own manual step is already listed.
func Without(items []Attention, covered []string) []Attention {
	var out []Attention
	for _, it := range items {
		if it.ID == "" || !slices.Contains(covered, it.ID) {
			out = append(out, it)
		}
	}
	return out
}

// Actionable counts the items that need the admin.
func Actionable(items []Attention) int {
	n := 0
	for _, it := range items {
		if !it.Info {
			n++
		}
	}
	return n
}

// WriteAttention prints the one "Needs your attention" section that closes a dry run or
// an apply, just before its final status line: only the items the admin can act on, each
// with its steps. It is left out when there are none. Items that need nothing follow,
// one line each, under "For information".
func WriteAttention(w io.Writer, items []Attention) {
	var b strings.Builder
	if n := Actionable(items); n > 0 {
		fmt.Fprintf(&b, "Needs your attention (%d):\n", n)
		for _, it := range items {
			if it.Info {
				continue
			}
			fmt.Fprintf(&b, "  - %s: %s\n", it.Kind, it.Title)
			for _, d := range it.Detail {
				fmt.Fprintf(&b, "      %s\n", d)
			}
		}
	}
	if n := len(items) - Actionable(items); n > 0 {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "For information (%d; nothing to do):\n", n)
		for _, it := range items {
			if it.Info {
				line := it.Title
				if len(it.Detail) > 0 {
					line += ": " + it.Detail[0]
				}
				fmt.Fprintf(&b, "  - %s\n", line)
			}
		}
	}
	_, _ = io.WriteString(w, b.String())
}

// WriteJSON prints the report with a summary, indented, followed by a newline.
func (r Report) WriteJSON(w io.Writer) error {
	if r.Actions == nil {
		r.Actions = []Action{}
	}
	out := struct {
		Report
		Summary map[Kind]int `json:"summary"`
	}{r, Summary(r.Actions)}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(out)
}
