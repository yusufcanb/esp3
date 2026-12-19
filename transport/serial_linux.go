package transport

import "golang.org/x/sys/unix"

const (
	setTermios = unix.TCSETS
	baudFlag   = unix.B57600
)
