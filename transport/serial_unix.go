//go:build linux || darwin || freebsd || openbsd

package transport

import (
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// Keep the descriptor nonblocking and registered with Go's poller. Closing a
// blocking Unix descriptor from another goroutine can leave a write stuck.
func openPort(path string) (io.ReadWriteCloser, error) {
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	// Raw 57600 8N1 with no flow control or terminal line processing.
	mode := unix.Termios{Cflag: unix.CLOCAL | unix.CREAD | unix.CS8 | baudFlag, Ispeed: unix.B57600, Ospeed: unix.B57600}
	mode.Cc[unix.VMIN] = 1
	if err := unix.IoctlSetTermios(fd, setTermios, &mode); err != nil {
		unix.Close(fd)
		return nil, &os.PathError{Op: "configure", Path: path, Err: err}
	}
	port := os.NewFile(uintptr(fd), path)
	// Fail immediately on devices where Close cannot interrupt I/O.
	if err := port.SetDeadline(time.Time{}); err != nil {
		port.Close()
		return nil, err
	}
	return port, nil
}
