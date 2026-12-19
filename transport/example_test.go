package transport_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/yusufcanb/esp3"
	"github.com/yusufcanb/esp3/eep"
	"github.com/yusufcanb/esp3/transport"
)

// Read a measurement from a sensor whose equipment profile is already known.
func ExampleConn_Receive() {
	stream := examplePeer(exchange{send: "55000A0701EBA500006608010203040001FFFFFFFF3C009D"})
	c := transport.NewConn(stream, transport.WithAutoTeachIn(false))
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	profile, err := eep.ParseProfile("A5-09-09")
	if err != nil {
		panic(err)
	}
	for {
		packet, err := c.Receive(ctx)
		if err != nil {
			panic(err)
		}
		if packet.Type != esp3.TypeRadioERP1 {
			continue
		}
		radio, err := packet.Radio()
		if err != nil {
			panic(err)
		}
		if radio.Sender != 0x01020304 || radio.RORG != esp3.RORG4BS || radio.Learn() {
			continue
		}
		readings, err := profile.Decode(radio)
		if err != nil {
			panic(err)
		}
		for _, reading := range readings {
			fmt.Println(reading.Shortcut, reading.Value, reading.Unit)
		}
		break
	}
	// Output: CO2 800 ppm
}

// Switch on channel 0 of a simulated actuator using the transmit base ID.
func ExampleConn_Send() {
	stream := examplePeer(baseIDExchange, exchange{
		want: "550009070156D2010064FF800000000301020304FF006A",
		send: "5500010002650000",
	})
	c := transport.NewConn(stream, transport.WithAutoTeachIn(false))
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	id, err := c.BaseID(ctx)
	if err != nil {
		panic(err)
	}
	profile, err := eep.ParseProfile("D2-01-01")
	if err != nil {
		panic(err)
	}
	packet, err := profile.Encode(eep.Transmission{
		Sender: id, Destination: 0x01020304,
		Selector: eep.Selector{Command: 1},
		Values:   map[string]any{"DV": 0, "IO": 0, "OV": 100},
	})
	if err != nil {
		panic(err)
	}
	if err := c.Send(ctx, packet); err != nil {
		panic(err)
	}
	fmt.Println("Controller acknowledged the command")
	// Output: Controller acknowledged the command
}

// Disable automatic replies before applying an application-specific pairing policy.
func ExampleWithAutoTeachIn() {
	stream := examplePeer(baseIDExchange,
		exchange{send: "55000D0701FDD480FF3E000101D2010203040001FFFFFFFF40003B"},
		exchange{
			want: "55000D0701FDD491FF3E000101D2FF800000000301020304FF0059",
			send: "5500010002650000",
		},
	)
	c := transport.NewConn(stream, transport.WithAutoTeachIn(false))
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	id, err := c.BaseID(ctx)
	if err != nil {
		panic(err)
	}
	packet, err := c.Receive(ctx)
	if err != nil {
		panic(err)
	}
	// This example processes the query immediately on an idle stream.
	// Leave part of the UTE response window for the bridge and radio.
	replyCtx, stop := context.WithTimeout(ctx, 400*time.Millisecond)
	defer stop()
	radio, err := packet.Radio()
	if err != nil || radio.Sender != 0x01020304 ||
		(radio.Destination != esp3.Broadcast && radio.Destination != id) {
		return
	}
	query, err := radio.UTE()
	if err != nil || query.IsResponse || !query.ResponseExpected || query.Request != esp3.UTETeachIn {
		return
	}
	if query.Profile.RORG != esp3.RORGVLD || query.Profile.Func != 1 || query.Profile.Type != 1 {
		return
	}
	reply, err := radio.UTEResponse(id, esp3.UTETeachInAccepted)
	if err != nil {
		panic(err)
	}
	if err := c.Send(replyCtx, reply); err != nil {
		panic(err)
	}
	fmt.Println("Sent acceptance to", radio.Sender)
	// Output: Sent acceptance to 01:02:03:04
}

// The examples use a scripted stream so they run without hardware. The
// simulated controller acknowledges a command only if every byte matches.
type exchange struct{ want, send string }

var baseIDExchange = exchange{want: "5500010005700838", send: "5500050002CE00FF800000DA"}

func examplePeer(steps ...exchange) net.Conn {
	host, peer := net.Pipe()
	go func() {
		defer peer.Close()
		for _, step := range steps {
			if step.want != "" {
				want, err := hex.DecodeString(step.want)
				if err != nil {
					panic(err)
				}
				got := make([]byte, len(want))
				if _, err := io.ReadFull(peer, got); err != nil || !bytes.Equal(got, want) {
					return
				}
			}
			data, err := hex.DecodeString(step.send)
			if err != nil {
				panic(err)
			}
			if _, err := peer.Write(data); err != nil {
				return
			}
		}
	}()
	return host
}
