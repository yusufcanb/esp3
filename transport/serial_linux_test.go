package transport_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/yusufcanb/esp3"
	"github.com/yusufcanb/esp3/transport"
	"golang.org/x/sys/unix"
)

// A pseudo-terminal exercises the serial driver and baud settings without
// touching a physical device.
func TestSerialPTY(t *testing.T) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	defer master.Close()
	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	c, err := transport.OpenSerial(fmt.Sprintf("/dev/pts/%d", n))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	mode, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	if mode.Cflag&unix.CBAUD != unix.B57600 || mode.Cflag&unix.CSIZE != unix.CS8 || mode.Cflag&(unix.CSTOPB|unix.PARENB) != 0 {
		t.Fatalf("unexpected 57600 8N1 configuration: %#x", mode.Cflag)
	}
	if err := master.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	ctx := testContext(t)
	sent := make(chan error, 1)
	go func() { sent <- c.Send(ctx, cmd(8)) }()
	expect(t, master, fromHex(t, "5500010005700838"))
	write(t, master, fromHex(t, "5500050002CE00FF800000DA"))
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	event := wire(t, reply(2))
	write(t, master, event)
	recv(t, c, ctx, event)

	// Stop reading the master. A maximum-size frame fills the kernel
	// buffer and leaves the write blocked until cancellation interrupts it.
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	go func() {
		sent <- c.Send(short, esp3.Packet{Type: esp3.TypeCommonCommand, Data: make([]byte, 65535)})
	}()
	select {
	case err := <-sent:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("blocked write: %v", err)
		}
	case <-time.After(time.Second):
		master.Close()
		t.Fatal("cancellation failed to interrupt serial write")
	}
}
