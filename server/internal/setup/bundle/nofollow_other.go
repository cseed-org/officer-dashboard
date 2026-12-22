//go:build !unix

package bundle

// noFollow is not available here; openChecked still compares the opened file with Lstat.
const noFollow = 0
