package cfprovision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"officerdashboard/internal/setup/plan"
)

// readModifyWrite PUTs body to path, reads the object back and compares it with before,
// ignoring the keys this write is meant to change (skip; the first is the one it sets).
// Any other change is printed with its old value and saved to a restore record; every
// later run refuses to start while that record exists. A write that could not be checked
// leaves its record too, which the next run compares with Cloudflare first (undamaged).
func (e *Engine) readModifyWrite(ctx context.Context, s Step, path, readPerm, writePerm, ref, record string,
	before, body map[string]json.RawMessage, skip ...string) error {
	read := func() (map[string]json.RawMessage, error) { return e.rawObject(ctx, readPerm, path) }
	after, saved, err := e.modifyAndCompare(ctx, s, path, read, writePerm, ref, record, before, body, skip...)
	if err != nil {
		return err
	}
	if k := skip[0]; jsonEqual(after[k], before[k]) && !jsonEqual(body[k], before[k]) {
		return &VerifyError{Step: s.Title, Expected: k + " set to " + string(body[k]), Got: []string{
			fmt.Sprintf("%s: still %s", k, orMissing(after[k])), "old values saved to " + saved + "; the next run compares them with Cloudflare and stops if anything is still wrong"}}
	}
	if err := os.Remove(saved); err != nil {
		return err
	}
	return e.verify(ctx, s, "")
}

// modifyAndCompare is readModifyWrite without the plan check at its end: it PUTs body,
// reads the object back with read and returns it once nothing but the skip keys changed,
// with the record of the old values for the caller to remove.
func (e *Engine) modifyAndCompare(ctx context.Context, s Step, path string, read func() (map[string]json.RawMessage, error), writePerm, ref, record string,
	before, body map[string]json.RawMessage, skip ...string) (map[string]json.RawMessage, string, error) {
	saved, err := e.savedPut(ctx, s, path, ref, writePerm, record, before, body, skip[0], body)
	if err != nil {
		return nil, "", err
	}
	after, err := read()
	if err != nil {
		return nil, "", fmt.Errorf("%s: the write succeeded, but reading it back failed (old values saved to %s): %w", s.Title, saved, err)
	}
	changed, added := changedKeys(before, after, skip...)
	for _, k := range added {
		fmt.Fprintf(e.out, "  note: Cloudflare now also returns %s = %s\n", k, after[k])
	}
	if len(changed) > 0 {
		file, ferr := e.saveRestore(record, path, before, after, changed)
		got := []string{"these settings changed although setup sent their old values:"}
		for _, k := range changed {
			got = append(got, fmt.Sprintf("  %s: was %s, now %s", k, orMissing(before[k]), orMissing(after[k])))
		}
		if ferr != nil {
			got = append(got, "the list of changes could not be saved ("+ferr.Error()+"); the old values are in "+saved)
		} else {
			got = append(got, "old values saved to "+file+"; setup will not run again until you restore them and delete that file")
			_ = os.Remove(saved)
		}
		return nil, "", &VerifyError{Step: s.Title, Expected: "only " + skip[0] + " to change", Got: got}
	}
	return after, saved, nil
}

// savedPut saves before to a restore record, then PUTs body, which changes key to its value
// in want. It returns the record for the caller to remove once the read-back is clean. A
// refused write changed nothing, so its record is removed here; one without a clear answer
// keeps it.
func (e *Engine) savedPut(ctx context.Context, s Step, path, ref, perm, record string, before, want map[string]json.RawMessage, key string, body any) (string, error) {
	file, err := e.saveRestore(record+unchecked, path, before, want, []string{key})
	if err != nil {
		return "", fmt.Errorf("%s: the old values could not be saved first, so nothing was sent: %w", s.Title, err)
	}
	err = e.send(ctx, s, "PUT", path, ref, perm, body, nil)
	var uncertain *UncertainError
	switch {
	case err == nil:
		return file, nil
	case errors.As(err, &uncertain):
		return "", fmt.Errorf("old values saved to %s: %w", file, err)
	}
	_ = os.Remove(file)
	return "", err
}

func orMissing(v json.RawMessage) string {
	if v == nil {
		return "(missing)"
	}
	return string(v)
}

// restorePrefix names restore records in Options.StateDir.
const restorePrefix = "cloudflare-restore-"

// unchecked ends the resource name of a record saved before a write: its changed keys are
// the ones setup meant to change, not damage.
const unchecked = "-unchecked"

type restoreChange struct {
	Before json.RawMessage `json:"before"`
	After  json.RawMessage `json:"after"`
}

type restoreRecord struct {
	Resource string                     `json:"resource"`
	Path     string                     `json:"path"`
	SavedAt  string                     `json:"saved_at"`
	Changed  map[string]restoreChange   `json:"changed"`
	Before   map[string]json.RawMessage `json:"before"`
}

// saveRestore writes the old values of the changed keys, and the whole object as it was,
// to a restore record in the state directory (mode 0600; settings only, no secret).
func (e *Engine) saveRestore(record, path string, before, after map[string]json.RawMessage, changed []string) (string, error) {
	if e.opt.StateDir == "" {
		return "", errors.New("no state directory")
	}
	now := time.Now().UTC()
	rec := restoreRecord{Resource: record, Path: path, SavedAt: now.Format(time.RFC3339), Changed: map[string]restoreChange{}, Before: before}
	for _, k := range changed {
		rec.Changed[k] = restoreChange{Before: before[k], After: after[k]}
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return "", err
	}
	file := filepath.Join(e.opt.StateDir, restorePrefix+record+"-"+now.Format("20060102T150405.000000000Z")+".json")
	if err := os.WriteFile(file, append(data, '\n'), 0o600); err != nil {
		return "", err
	}
	return file, nil
}

// pendingRestores lists restore records left in dir.
func pendingRestores(dir string) ([]string, error) {
	if dir == "" {
		return nil, nil
	}
	files, err := filepath.Glob(filepath.Join(dir, restorePrefix+"*.json"))
	if err != nil {
		return nil, fmt.Errorf("cannot list the state directory: %w", err)
	}
	sort.Strings(files)
	return files, nil
}

// undamaged reports whether file is the record of an unchecked write and Cloudflare now
// shows the object as it was before that write, or with only the change setup meant.
func (e *Engine) undamaged(ctx context.Context, file string) bool {
	raw, err := os.ReadFile(file)
	var rec restoreRecord
	if err != nil || json.Unmarshal(raw, &rec) != nil || !strings.HasSuffix(rec.Resource, unchecked) {
		return false
	}
	var live map[string]json.RawMessage
	i := strings.LastIndex(rec.Path, "/")
	switch {
	case i > 0 && strings.HasSuffix(rec.Path[:i], "/policies"):
		live, err = e.rawPolicy(ctx, signInTarget{listPath: rec.Path[:i], pol: plan.Policy{ID: stringField(rec.Before, "id")}})
	case rec.Path == e.tunnelConfigPath():
		live, err = e.tunnelConfig(ctx)
	default:
		live, err = e.rawObject(ctx, "", rec.Path)
	}
	if err != nil {
		return false
	}
	meant := []string{"updated_at"}
	for k, c := range rec.Changed {
		if !jsonEqual(live[k], c.Before) && !jsonEqual(live[k], c.After) {
			return false
		}
		meant = append(meant, k)
	}
	changed, _ := changedKeys(rec.Before, live, meant...)
	return len(changed) == 0
}

// writable returns the fields of obj named in fields.
func writable(obj map[string]json.RawMessage, fields []string) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for _, k := range fields {
		if v, ok := obj[k]; ok {
			out[k] = v
		}
	}
	return out
}

// changedKeys compares before and after, ignoring skip. changed lists the keys that were
// present before and now differ or are gone; added lists keys Cloudflare returns only
// after the write (a default it fills in, for example), which are reported, not failed.
func changedKeys(before, after map[string]json.RawMessage, skip ...string) (changed, added []string) {
	for k, v := range before {
		if slices.Contains(skip, k) {
			continue
		}
		if w, ok := after[k]; !ok || !jsonEqual(v, w) {
			changed = append(changed, k)
		}
	}
	for k := range after {
		if _, ok := before[k]; !ok && !slices.Contains(skip, k) {
			added = append(added, k)
		}
	}
	sort.Strings(changed)
	sort.Strings(added)
	return changed, added
}

func jsonEqual(a, b any) bool {
	norm := func(v any) any {
		raw, ok := v.(json.RawMessage)
		if !ok {
			var err error
			if raw, err = json.Marshal(v); err != nil {
				return nil
			}
		}
		var out any
		if json.Unmarshal(raw, &out) != nil {
			return nil
		}
		return out
	}
	return reflect.DeepEqual(norm(a), norm(b))
}

func jsonString(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}

func stringField(m map[string]json.RawMessage, k string) string {
	var s string
	if raw, ok := m[k]; ok {
		_ = json.Unmarshal(raw, &s)
	}
	return s
}
