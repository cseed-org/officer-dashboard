package cfprovision

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"officerdashboard/internal/setup/plan"
)

// BlockedError means the run refused to start: nothing was written.
type BlockedError struct{ Reasons []string }

func (e *BlockedError) Error() string {
	return "setup did not start, and changed nothing:\n  - " + strings.Join(e.Reasons, "\n  - ")
}

// PlanChangedError means the account no longer matches the plan the run was given (the
// preview), so the run stopped before the first write.
type PlanChangedError struct{ Changes []string }

func (e *PlanChangedError) Error() string {
	return "the Cloudflare account changed since the preview, so setup changed nothing; run the preview again:\n  - " + strings.Join(e.Changes, "\n  - ")
}

// PermissionError is a request Cloudflare refused because the setup token lacks a
// permission (401 with code 1001, or 403).
type PermissionError struct {
	Permission   string
	Method, Path string
	Cause        string
}

func (e *PermissionError) Error() string {
	return fmt.Sprintf("the setup token lacks the %q permission: Cloudflare refused %s %s (%s). Add it to the token and run setup again; it continues where it stopped",
		e.Permission, e.Method, e.Path, e.Cause)
}

// UncertainError is a write whose outcome is unknown: a 5xx, a 429, a timeout or a lost
// connection. The resource may exist. Setup reads the account first on every run and
// matches what exists, so running it again creates no second copy.
type UncertainError struct {
	Step, Method, Path, Cause string
}

func (e *UncertainError) Error() string {
	return fmt.Sprintf("%s: %s %s did not complete (%s); it may or may not have taken effect. Setup stopped here. Run it again: it reads the account first and will not create a second copy",
		e.Step, e.Method, e.Path, e.Cause)
}

// RejectedError is a write Cloudflare answered with a client error other than a
// permission error: the request body or the account state was not what setup expected.
type RejectedError struct {
	Step, Method, Path, Cause string
}

func (e *RejectedError) Error() string {
	return fmt.Sprintf("%s: Cloudflare refused %s %s (%s). Setup stopped here; nothing after this step was changed", e.Step, e.Method, e.Path, e.Cause)
}

// VerifyError is a write whose read-back does not match what setup asked for.
type VerifyError struct {
	Step       string
	ResourceID string
	Expected   string
	Got        []string
}

func (e *VerifyError) Error() string {
	id := e.ResourceID
	if id == "" {
		id = "(no ID)"
	}
	return fmt.Sprintf("%s: the write succeeded, but reading it back does not match. Resource %s; expected %s; Cloudflare now shows:\n    %s\nSetup stopped here; nothing after this step was changed",
		e.Step, id, e.Expected, strings.Join(e.Got, "\n    "))
}

// SinkError means a secret Cloudflare handed out could not be kept on the host. The run
// stops: the secret is in this process's memory only. Recovery says how to get a new one.
type SinkError struct {
	Secret     SecretName
	ResourceID string
	Cause      string
	Recovery   string
}

func (e *SinkError) Error() string {
	return fmt.Sprintf("could not keep the %s for %s on the host (%s). The secret was never printed and is now lost. %s",
		e.Secret, e.ResourceID, e.Cause, e.Recovery)
}

// NotInPlaceError is a secret the sink kept durably, but not where the install reads it:
// a file was already there, which the sink never replaces, so the new value was saved
// beside it. The secret is not lost, but the install would run with the old file, so the
// run stops before anything that depends on it. A SecretSink returns it with Detail set
// (where the new value is, which file is older); the engine fills Secret and ResourceID.
type NotInPlaceError struct {
	Secret     SecretName
	ResourceID string
	Detail     string
}

func (e *NotInPlaceError) Error() string {
	return fmt.Sprintf("the new %s for %s is kept on the host, but not where the install reads it. %s. Setup stopped here, so nothing that depends on it was changed; "+
		"run setup again once the new value is in place (it refuses to start while a set-aside copy is there)",
		e.Secret, orNone(e.ResourceID), e.Detail)
}

// IncompleteSecretError is a secret whose part Cloudflare never shows again is on the host,
// but another part (one Cloudflare still shows) could not be written, or a write reported a
// problem after the file was in place. The secret is not lost, so this is not a SinkError;
// the run stops, and Detail says what is missing or went wrong.
type IncompleteSecretError struct {
	Secret     SecretName
	ResourceID string
	Detail     string
}

func (e *IncompleteSecretError) Error() string {
	return fmt.Sprintf("the %s for %s is on the host, but storing it did not finish cleanly: %s. Setup stopped here, so nothing that depends on it was changed",
		e.Secret, orNone(e.ResourceID), e.Detail)
}

// ShapeError is a create whose response lacked a field setup depends on.
type ShapeError struct {
	Step, ResourceID, Missing, Recovery string
}

func (e *ShapeError) Error() string {
	return fmt.Sprintf("%s: Cloudflare's response did not include %s (resource %s). Setup stopped here. %s", e.Step, e.Missing, orNone(e.ResourceID), e.Recovery)
}

func orNone(s string) string {
	if s == "" {
		return "(no ID)"
	}
	return s
}

// lastCheck compares the last reading with the plan before the run. A line a step made ok
// must be ok still. A line no step touched must not be gone; when it is only unreadable or
// drift, the closing report lists it. Without the zone nothing else was read.
func lastCheck(steps []Step, before, final []plan.Action) error {
	var got, unread []string
	for _, a := range before {
		// worker.secret never reads back ok: Cloudflare does not return its value.
		made := slices.ContainsFunc(steps, func(s Step) bool {
			return s.ActionID == a.ID || slices.Contains(s.Fulfils, a.ID) && a.ID != "worker.secret"
		})
		if !made && a.Kind != plan.OK {
			continue
		}
		i := slices.IndexFunc(final, func(f plan.Action) bool { return f.ID == a.ID })
		switch {
		case i < 0:
			if made { // the plan leaves the sign-in policy line out when it cannot read the applications
				unread = append(unread, a.Resource+" "+a.Name)
			}
		case final[i].Kind == plan.Create:
			got = append(got, fmt.Sprintf("missing %s %q%s", final[i].Resource, final[i].Name, firstDetail(final[i])))
		case final[i].Kind != plan.OK && (made || a.ID == "zone"):
			got = append(got, fmt.Sprintf("%s %s %q%s", final[i].Kind, final[i].Resource, final[i].Name, firstDetail(final[i])))
		}
	}
	if len(unread) > 0 {
		got = append(got, "not checked: "+strings.Join(unread, ", "))
	}
	if len(got) == 0 {
		return nil
	}
	return errors.New("Cloudflare now shows\n    " + strings.Join(got, "\n    "))
}
