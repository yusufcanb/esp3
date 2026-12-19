//go:build !linux && !darwin && !freebsd && !openbsd && !windows

package transport

import (
	"fmt"
	"io"
	"runtime"
)

func openPort(path string) (io.ReadWriteCloser, error) {
	return nil, fmt.Errorf("esp3: serial devices unavailable on %s", runtime.GOOS)
}
