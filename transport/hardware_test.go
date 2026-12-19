package transport_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/yusufcanb/esp3"
	"github.com/yusufcanb/esp3/transport"
)

// TestSerialController is opt-in. The two read commands do not change
// controller settings. Disable pairing even if a query arrives during the test.
func TestSerialController(t *testing.T) {
	path := os.Getenv("ESP3_TEST_SERIAL_PORT")
	if path == "" {
		t.Skip("set ESP3_TEST_SERIAL_PORT to an available ESP3 controller")
	}
	c, err := transport.OpenSerial(path, transport.WithAutoTeachIn(false))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := c.Close(); err != nil {
			t.Errorf("close serial controller: %v", err)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := c.Version(ctx); err != nil {
		t.Fatalf("CO_RD_VERSION: %v", err)
	}
	if _, err := c.BaseID(ctx); err != nil {
		// An invalid ID may be included in the underlying error.
		if errors.Is(err, esp3.ErrInvalidData) {
			t.Fatal("CO_RD_IDBASE: invalid controller response")
		}
		t.Fatalf("CO_RD_IDBASE: %v", err)
	}
}
