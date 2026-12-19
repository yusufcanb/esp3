package transport

import (
	"io"
	"math"
	"os"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Keep the handle valid until all overlapped operations finish, even if a
// read and a write are both outstanding when the connection is canceled.
type serialPort struct {
	handle  windows.Handle
	mu      sync.Mutex
	closed  bool
	pending sync.WaitGroup
}

func openPort(path string) (io.ReadWriteCloser, error) {
	if strings.HasPrefix(strings.ToUpper(path), "COM") {
		path = "\\\\.\\" + path
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return nil, err
	}
	if err = configure(h); err != nil {
		windows.CloseHandle(h)
		return nil, err
	}
	return &serialPort{handle: h}, nil
}

func configure(h windows.Handle) error {
	var mode windows.DCB
	mode.DCBlength = uint32(unsafe.Sizeof(mode))
	if err := windows.GetCommState(h, &mode); err != nil {
		return err
	}
	mode.BaudRate = windows.CBR_57600
	mode.ByteSize = 8
	mode.Parity = windows.NOPARITY
	mode.StopBits = windows.ONESTOPBIT
	const binaryMode = 1
	mode.Flags = binaryMode | windows.DTR_CONTROL_ENABLE | windows.RTS_CONTROL_ENABLE
	if err := windows.SetCommState(h, &mode); err != nil {
		return err
	}
	// Return buffered data or wait up to one second for the first byte.
	return windows.SetCommTimeouts(h, &windows.CommTimeouts{
		ReadIntervalTimeout: math.MaxUint32, ReadTotalTimeoutMultiplier: math.MaxUint32, ReadTotalTimeoutConstant: 1000,
	})
}

func (p *serialPort) Read(b []byte) (int, error) {
	for {
		n, err := p.transfer(b, windows.ReadFile)
		if n != 0 || err != nil || len(b) == 0 {
			return n, err
		}
	}
}

func (p *serialPort) Write(b []byte) (int, error) {
	return p.transfer(b, windows.WriteFile)
}

type startIO func(windows.Handle, []byte, *uint32, *windows.Overlapped) error

func (p *serialPort) transfer(b []byte, start startIO) (int, error) {
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(event)
	op := &windows.Overlapped{HEvent: event}
	var n uint32
	// Hold the lock only while submitting I/O so Close cannot miss it.
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return 0, os.ErrClosed
	}
	p.pending.Add(1)
	defer p.pending.Done()
	err = start(p.handle, b, &n, op)
	p.mu.Unlock()
	if err == windows.ERROR_IO_PENDING {
		err = windows.GetOverlappedResult(p.handle, op, &n, true)
	}
	runtime.KeepAlive(b)
	return int(n), err
}

func (p *serialPort) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	err := windows.CancelIoEx(p.handle, nil)
	p.mu.Unlock()
	p.pending.Wait()
	closeErr := windows.CloseHandle(p.handle)
	if err != nil && err != windows.ERROR_NOT_FOUND {
		return err
	}
	return closeErr
}
