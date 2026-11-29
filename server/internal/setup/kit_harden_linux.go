//go:build linux

package setup

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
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
