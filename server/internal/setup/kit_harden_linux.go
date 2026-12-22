//go:build linux

package setup

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"

	"officerdashboard/internal/setup/hostfiles"
)

// kitHarden keeps the key out of core dumps before it is made: the process is marked not
// dumpable (no core file, and no ptrace or /proc/<pid>/mem read by other processes of the
// same user), and the core size limit is set to zero.
func kitHarden() error {
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		return fmt.Errorf("turning off core dumps failed (%v)", err)
	}
	if err := unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{}); err != nil {
		return fmt.Errorf("turning off core dumps failed (%v)", err)
	}
	return nil
}

// kitSwapOn reports whether the kernel lists any swap area (/proc/swaps shows the host's
// inside a container).
func kitSwapOn() bool {
	raw, err := os.ReadFile("/proc/swaps")
	if err != nil {
		return false
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	return len(lines) > 1
}

// kitLockFile takes an exclusive flock on path until the returned function runs, so two
// kit runs never check and write backup.env at the same time (review N-2 of #133). The
// write replaces the file by rename, so a run that waited re-reads the new file under
// the lock and finds the recipient the other wrote.
func kitLockFile(path string) (func(), error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, hostfiles.Pathless(err)
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
		f.Close()
	}, nil
}
