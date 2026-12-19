//go:build darwin || freebsd || openbsd

package transport

import "golang.org/x/sys/unix"

const (
	setTermios = unix.TIOCSETA
	baudFlag   = 0 // Input and output speeds have dedicated fields.
)
