package transport

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// A local named pipe supports the same overlapped operations as a COM
// handle. Leave the client idle so the server read and large write block.
func TestCloseOverlappedIO(t *testing.T) {
	name, err := windows.UTF16PtrFromString(fmt.Sprintf("\\\\.\\pipe\\esp3-test-%d", os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	server, err := windows.CreateNamedPipe(name, windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_OVERLAPPED|windows.FILE_FLAG_FIRST_PIPE_INSTANCE,
		windows.PIPE_REJECT_REMOTE_CLIENTS, 1, 1024, 1024, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	port := &serialPort{handle: server}
	client, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		port.Close()
		t.Fatal(err)
	}
	defer windows.CloseHandle(client)
	submitted := make(chan error, 2)
	finished := make(chan error, 2)
	for _, start := range []startIO{windows.ReadFile, windows.WriteFile} {
		go func() {
			_, err := port.transfer(make([]byte, 1<<20), func(h windows.Handle, b []byte, n *uint32, op *windows.Overlapped) error {
				err := start(h, b, n, op)
				submitted <- err
				return err
			})
			finished <- err
		}()
	}
	deadline := time.After(5 * time.Second)
	for range 2 {
		select {
		case err := <-submitted:
			if !errors.Is(err, windows.ERROR_IO_PENDING) {
				t.Errorf("expected pending I/O, got %v", err)
			}
		case <-deadline:
			t.Fatal("I/O submission stalled")
		}
	}
	closed := make(chan error, 1)
	go func() { closed <- port.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-deadline:
		t.Fatal("Close did not interrupt pending I/O")
	}
	for range 2 {
		select {
		case err := <-finished:
			if !errors.Is(err, windows.ERROR_OPERATION_ABORTED) {
				t.Fatalf("expected canceled I/O, got %v", err)
			}
		case <-deadline:
			t.Fatal("I/O did not return after Close")
		}
	}
	if _, err := port.Write([]byte{0}); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("write after close: %v", err)
	}
}
