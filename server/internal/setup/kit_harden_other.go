//go:build !linux

package setup

// kitHarden does nothing off Linux: setup runs in the Linux image, and other systems are
// only for building and tests.
func kitHarden() error { return nil }

func kitSwapOn() bool { return false }
