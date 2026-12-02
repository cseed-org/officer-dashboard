package setup

import "golang.org/x/sys/unix"

// flushInput discards input that is waiting on the terminal fd and has not been read
// (tcflush(fd, TCIFLUSH)), such as a second line pasted together with the setup code.
// The setup container is Linux.
func flushInput(fd int) error {
	return unix.IoctlSetInt(fd, unix.TCFLSH, unix.TCIFLUSH)
}

// hideInput puts the terminal in the mode used by term.ReadPassword before a
// prompt is shown. Keep signal processing enabled so Ctrl-C reaches the guard.
func hideInput(fd int) (func(), error) {
	saved, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return nil, err
	}
	mode := *saved
	mode.Lflag &^= unix.ECHO | unix.ECHONL
	mode.Lflag |= unix.ICANON | unix.ISIG
	mode.Iflag |= unix.ICRNL
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, &mode); err != nil {
		return nil, err
	}
	return func() { _ = unix.IoctlSetTermios(fd, unix.TCSETS, saved) }, nil
}
