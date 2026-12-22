// Package hostfilestest holds a fake file owner, so the setup tests run without root. Only tests import it.
package hostfilestest

import (
	"os"

	"officerdashboard/internal/setup/hostfiles"
)

type MemOwner struct{ owned []owned }
type owned struct {
	info os.FileInfo
	ids  hostfiles.IDs
}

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
