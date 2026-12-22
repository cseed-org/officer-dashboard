package setup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"officerdashboard/internal/setup/cfprovision"
	"officerdashboard/internal/setup/hostfiles"
	"officerdashboard/internal/setup/kit"
	"officerdashboard/internal/setup/plan"
)

// stateSignInGroup is the setup-state.json key holding the ID of the sign-in group setup
// found or created, so `setup verify` can tell a group ID set by hand from setup's own.
const stateSignInGroup = "signin_group_id"

// notSetupState says why setup-state.json is not a file setup wrote.
type notSetupState string

func (e notSetupState) Error() string { return "it is " + string(e) }

// readSetupState reads setup-state.json: nil when it does not exist, a notSetupState error
// when it is not a regular file or not a JSON object.
func readSetupState(dir string) (map[string]any, error) {
	path := filepath.Join(dir, hostfiles.StateFile)
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, hostfiles.Pathless(err)
	}
	if !info.Mode().IsRegular() {
		return nil, notSetupState("not a regular file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, hostfiles.Pathless(err)
	}
	var state map[string]any
	if err := json.Unmarshal(raw, &state); err != nil || state == nil {
		return nil, notSetupState("not a JSON object")
	}
	return state, nil
}

// writeSetupState records the non-secret facts the recovery kit shows in setup-state.json
// in the deploy directory (git-ignored, mode 0600, owner root): the name prefix, the
// service tokens' names and, when Cloudflare gave them, their expiry dates (review N-5 of
// #133), and the sign-in group's ID. Keys it does not set are kept. A file that is not a regular JSON object is left
// alone and reported.
func writeSetupState(dir string, owner hostfiles.Owner, d plan.Desired, servicesExpiry, backupsExpiry, signInGroup string) error {
	state, err := readSetupState(dir)
	var not notSetupState
	switch {
	case errors.As(err, &not):
		return fmt.Errorf("%s is %s; left alone", hostfiles.StateFile, string(not))
	case err != nil:
		return fmt.Errorf("%s: %v", hostfiles.StateFile, err)
	case state == nil:
		state = map[string]any{}
	}
	set := func(key, value string) {
		if value != "" {
			state[key] = value
		}
	}
	state[kit.StateNamePrefix] = d.NamePrefix
	set(kit.StateServicesName, plan.TokenName(d, plan.TokenServices))
	set(kit.StateBackupsName, plan.TokenName(d, plan.TokenBackups))
	set(kit.StateServicesExpiry, servicesExpiry)
	set(kit.StateBackupsExpiry, backupsExpiry)
	set(stateSignInGroup, signInGroup)
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	root := hostfiles.Root
	return hostfiles.WriteFileAtomic(filepath.Join(dir, hostfiles.StateFile), append(data, '\n'), 0o600, &root, owner)
}

// recordState writes setup-state.json after a run that read back ok. A failure is reported
// and changes nothing else: the file only helps the kit say when the tokens expire.
func recordState(deps Deps, dir string, owner hostfiles.Owner, d plan.Desired, eng *cfprovision.Engine) {
	services, backups := eng.TokenExpiry()
	if err := writeSetupState(dir, owner, d, services, backups, eng.AccessIDs().SignInGroupID); err != nil {
		fmt.Fprintf(deps.Stderr, "setup: could not record the service tokens' names and expiry dates (%v); `scripts/setup kit` will say where Cloudflare shows them\n", err)
	}
}
