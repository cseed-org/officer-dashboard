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

// LastCheckError means every step was written and read back ok, but the last reading of
// the whole account failed or no longer shows it so.
type LastCheckError struct {
	Steps int
	Cause error
}

func (e *LastCheckError) Error() string {
	return fmt.Sprintf("all %d steps were written and each read back ok, but the last check of the whole account failed: %v\n"+
		"So setup did not write the Access and backup settings on this host. Nothing needs undoing: run setup again, which reads the account first and does only what is missing", e.Steps, e.Cause)
}

func (e *LastCheckError) Unwrap() error { return e.Cause }

// lastCheck compares the last reading with the plan before the run: every line that was ok
// then, or that a step made ok, must be ok now.
func lastCheck(steps []Step, before, final []plan.Action) error {
	var got, unread []string
	for _, a := range before {
		// worker.secret never reads back ok: Cloudflare does not return its value.
		made := func(s Step) bool {
			return s.ActionID == a.ID || slices.Contains(s.Fulfils, a.ID) && a.ID != "worker.secret"
		}
		if a.Kind != plan.OK && !slices.ContainsFunc(steps, made) {
			continue
		}
		i := slices.IndexFunc(final, func(f plan.Action) bool { return f.ID == a.ID })
		if i < 0 {
			unread = append(unread, a.Resource+" "+a.Name)
		} else if now := final[i]; now.Kind != plan.OK {
			got = append(got, fmt.Sprintf("%s %s %q%s", now.Kind, now.Resource, now.Name, firstDetail(now)))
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
