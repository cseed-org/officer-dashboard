// Package hostfilestest holds the fake file owner of the setup tests. Only tests import it.
package hostfilestest

import (
	"officerdashboard/internal/setup/hostfiles"
	"os"
)

type owned struct {
	info os.FileInfo
	ids  hostfiles.IDs
}

// MemOwner records ownership by file identity, so tests run without root.
type MemOwner struct{ owned []owned }

func (o *MemOwner) Chown(path string, ids hostfiles.IDs) error {
	info, err := os.Lstat(path)
	if err == nil {
		o.owned = append(o.owned, owned{info, ids})
	}
	return err
}

func (o *MemOwner) Owner(path string) (hostfiles.IDs, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return hostfiles.IDs{}, err
	}
	for i := len(o.owned) - 1; i >= 0; i-- {
		if os.SameFile(o.owned[i].info, info) {
			return o.owned[i].ids, nil
		}
	}
	return hostfiles.Root, nil
}
