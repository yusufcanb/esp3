# Using ESP3 from Go

The Go port is under review on `migration/golang`. It requires Go 1.22 or
later. The Go packages use the same equipment profile catalog as Python and
can run without a Python installation. The existing Python package remains
available during the migration.

## Try it without hardware

Run these commands from a checkout containing the Go port and examples.

```sh
go test -count=1 -v -run '^Example' ./transport
go test -count=1 ./...
```

The [three executable examples](transport/example_test.go) use an in-memory
controller. All addresses are synthetic. The peer checks the complete
outgoing frame before returning a successful controller response.

| Example | What it demonstrates | Expected output |
| --- | --- | --- |
| `ExampleConn_Receive` | Select a known A5-09-09 sensor and decode its CO₂ reading | `CO2 800 ppm` |
| `ExampleConn_Send` | Read the base ID and address a D2-01-01 command to one actuator | `Controller acknowledged the command` |
| `ExampleWithAutoTeachIn` | Disable automatic replies and accept a specific teach-in query | `Sent acceptance to 01:02:03:04` |

The simulated command switches output channel 0 to 100%. Before sending
to hardware, check the destination, channel and connected load. In this
profile, channel code 30 selects all outputs on the addressed device.

For local development in a separate Go application, point a temporary module
replacement at your checkout. Run this from the application's module root
and substitute the absolute path to the ESP3 repository.

```sh
go mod edit -replace=github.com/yusufcanb/esp3=/absolute/path/to/esp3
go get github.com/yusufcanb/esp3/transport github.com/yusufcanb/esp3/eep
```

Keep the local replacement out of shared commits. The migration branch
has no release tag yet.

## Choose a connection

Import `github.com/yusufcanb/esp3/transport`. Replace the simulated stream
in the examples with one of these entry points.

- Use `transport.OpenSerial(path, transport.WithAutoTeachIn(false))` to
  monitor a serial controller at 57600 baud, 8N1.
- Use `transport.DialTCP(ctx, address, transport.WithAutoTeachIn(false))`
  to connect to a serial bridge. The dial context governs connection setup.
- Use `transport.NewConn(stream, transport.WithAutoTeachIn(false))` with
  a newly accepted TCP connection. Closing the stream must interrupt
  concurrent reads and writes.

Close the connection after a successful open with `defer conn.Close()`.
Use one connection per controller. Give it exclusive ownership of the stream
with no commands outstanding. Multiple goroutines may share the connection.
In a long-running application, keep a receive loop active while sending.

**Automatic Universal Teach-In replies are enabled by default.** Each call
above turns them off for passive monitoring. Omit the option for automatic
acceptance of eligible requests. The query also reaches `Receive`. Sending
a second reply from that loop would duplicate the automatic response.

## Move a Python consumer to Go

| Python operation | Go equivalent | Behavior to account for |
| --- | --- | --- |
| `Packet.parse_msg` | `esp3.Parse` or `esp3.NewDecoder` | Keep one decoder per stream. Copy borrowed slices from `Parse` before reusing its buffer. |
| Communicator queue or callback | `conn.Receive(ctx)` | Dispatch by packet type. Handle recoverable frame errors and keep draining the bounded inbox. |
| `packet.parse_eep` | `eep.ParseProfile` and `profile.Decode` | Configure each sender's profile. Readings are ordered and include the raw code, typed value and unit. |
| `RadioPacket.create` | `profile.Encode` | Set sender, destination and command explicitly. Use `DecodeWith` and a direction for A5-20-01. |
| `communicator.send` | `conn.Send(ctx, packet)` | Go waits for the controller acknowledgement. Check the actuator's status telegram separately to confirm the physical action. |
| `communicator.base_id` | `conn.BaseID(ctx)` | A successful lookup is cached per connection. `conn.Version(ctx)` returns controller details. |

Use `conn.Request` when you need the response bytes. A nonzero controller
return code is available through `errors.As` with `*transport.ControllerError`.
Supply deadlines for all operations. Canceling a queued command or a receive
wait leaves the connection usable. A canceled active exchange, response
timeout or queue overflow requires a new connection.

The examples fail immediately on unexpected input. A service should handle
recoverable CRC and empty-frame errors, forward other packets to their
handlers and apply its reconnect policy after a terminal error.

## Control pairing

The manual example handles one fresh query on an idle stream. It checks the
sender, destination, requested action and advertised profile before sending
an addressed acceptance. Its 400 ms context bounds the entire send including
acknowledgement. In a busy service, account for time already spent in the
queue and avoid answering stale queries. The automatic responder starts
its timer when it decodes the query.

Automatic mode skips deletions, replies and queries that request no response.
A successful controller acknowledgement confirms the local exchange.
Persist device and profile associations separately in the application.

See the [migration plan](MIGRATION.md) for wire compatibility decisions,
transport limits and verification steps.
