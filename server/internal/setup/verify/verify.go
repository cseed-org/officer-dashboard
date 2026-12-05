// Package verify is what `dashboard setup verify` checks and how it reports them: each
// check is ok, a problem, could not be checked, or for information, with what was found,
// what was expected and what to do. The probes here only read: they send GET requests (and the
// OAuth checks of mcpcheck.Run, which change nothing) and never write to the host,
// Cloudflare or Discord.
package verify

import (
	"fmt"
	"io"
	"strings"

	"officerdashboard/internal/setup/plan"
)

// Status is the outcome of one check.
type Status string

const (
	OK        Status = "ok"
	Problem   Status = "problem"
	Unchecked Status = "could not check"
	// Info is a check that found nothing wrong but a state worth knowing, such as a
	// setting deliberately left in a transitional mode. It never changes the exit code.
	Info Status = "info"
	// Pending is a check that found nothing wrong now but a step still to take later, such
	// as Access report mode awaiting the switch to enforce. It is listed under "Needs your
	// attention" with what to do, and never changes the exit code.
	Pending Status = "pending"
)

// Check is one line of the report. Found and Expected are plain sentences; Do holds one
// or two ways forward, the first the one to try first. A step that deletes or replaces
// something says so and never comes first.
type Check struct {
	Section  string
	Name     string
	Status   Status
	Found    string
	Expected string
	Do       []string
}

// Sections, in the order the report prints them.
const (
	SectionHost      = "Host files"
	SectionServices  = "Services"
	SectionDashboard = "Dashboard and Access"
	SectionBackups   = "Backups"
	SectionTokens    = "Service tokens"
	SectionDiscord   = "Discord"
	SectionSync      = "Access sync"
)

var sections = []string{SectionHost, SectionServices, SectionDashboard, SectionBackups, SectionTokens, SectionDiscord, SectionSync}

// Report is every check of one run.
type Report struct {
	Target string // the dashboard origin, for the heading
	Checks []Check
}

// Add appends checks.
func (r *Report) Add(c ...Check) { r.Checks = append(r.Checks, c...) }

// Count is how many checks have status s.
func (r *Report) Count(s Status) int {
	n := 0
	for _, c := range r.Checks {
		if c.Status == s {
			n++
		}
	}
	return n
}

// Code is the exit code: 0 when every check is ok, 1 when any is a problem, 3 when none
// is a problem but something could not be checked.
func (r *Report) Code() int {
	switch {
	case r.Count(Problem) > 0:
		return 1
	case r.Count(Unchecked) > 0:
		return 3
	}
	return 0
}

// Write prints the report: every check by section, then one "Needs your attention"
// section in the form `setup apply` prints, holding only the problems and the checks that
// could not run, then the counts. Every value in hide is replaced by [redacted] wherever
// it appears, so no secret reaches the output even if a check's text ever held one.
func (r *Report) Write(w io.Writer, hide ...string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Verify %s (reads only: nothing is changed)\n", r.Target)
	for _, s := range sections {
		first := true
		for _, c := range r.Checks {
			if c.Section != s {
				continue
			}
			if first {
				fmt.Fprintf(&b, "\n%s:\n", s)
				first = false
			}
			fmt.Fprintf(&b, "  %-16s %s: %s\n", c.Status, c.Name, c.Found)
		}
	}
	var items []plan.Attention
	for _, c := range r.Checks {
		if c.Status == OK {
			continue
		}
		var d []string
		if c.Found != "" {
			d = append(d, "Found: "+c.Found)
		}
		if c.Expected != "" {
			d = append(d, "Expected: "+c.Expected)
		}
		for i, do := range c.Do {
			label := "What to do: "
			if i > 0 {
				label = "Or: "
			}
			d = append(d, label+do)
		}
		if c.Status == Info {
			// Listed under "For information" as one line: the finding, then what to do
			// before it matters, so a fix (such as for settings ignored while Access is off)
			// is not lost.
			line := c.Found
			for i, do := range c.Do {
				if i == 0 {
					line += "; what to do: " + do
				} else {
					line += "; or: " + do
				}
			}
			items = append(items, plan.Attention{Kind: string(c.Status), Title: c.Section + ": " + c.Name, Detail: []string{line}, Info: true})
			continue
		}
		items = append(items, plan.Attention{Kind: string(c.Status), Title: c.Section + ": " + c.Name, Detail: d})
	}
	if len(items) > 0 {
		b.WriteByte('\n')
		var att strings.Builder
		plan.WriteAttention(&att, items)
		b.WriteString(att.String())
	}
	fmt.Fprintf(&b, "\n%d ok, %d %s, %d could not be checked", r.Count(OK), r.Count(Problem), plural(r.Count(Problem), "problem", "problems"), r.Count(Unchecked))
	if n := r.Count(Pending); n > 0 {
		fmt.Fprintf(&b, ", %d pending", n)
	}
	if n := r.Count(Info); n > 0 {
		fmt.Fprintf(&b, ", %d for information", n)
	}
	b.WriteString(".\n")
	switch {
	case r.Code() == 0 && r.Count(Pending) > 0:
		b.WriteString("No problem found; the pending items above are steps still to take.\n")
	case r.Code() == 0:
		b.WriteString("The install works as the documentation describes.\n")
	case r.Code() == 3:
		b.WriteString("No problem found, but not everything could be checked: see the items above.\n")
	}
	out := b.String()
	for _, h := range hide {
		if len(h) >= 4 {
			out = strings.ReplaceAll(out, h, "[redacted]")
		}
	}
	_, err := io.WriteString(w, out)
	return err
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
