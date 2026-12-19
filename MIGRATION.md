# ESP3 migration to Go

The goal is an independent Go module at `github.com/yusufcanb/esp3`. Consumers
should be able to read and write EnOcean telegrams without a Python runtime.
The Python package stays available during the port.

**Current step — Phase 5.** [Migration CI and the ARM64 timer fix](https://github.com/yusufcanb/esp3/pull/6)
have merged. See [verification results and commands](VERIFICATION.md) for
compatibility, benchmarks and the pending hardware checks.

## Branches and milestones

Use `migration/golang` as the integration branch. Start each branch below from
it and open a pull request back to it. Keep `master` stable until the maintainer
approves the final switch. Keep existing consumers pinned during the migration.
Follow the [independent review procedure](AGENTS.md#independent-review-before-every-pull-request)
before opening every PR, including drafts, and before pushing follow-up changes.

| Phase | Branch | Completion criteria | Status |
| --- | --- | --- | --- |
| 0. Reference behavior | `migration/baseline` | Python tests pass, reference frames and catalog are verified, framing API agreed | Merged in #1 |
| 1. Framing | `migration/protocol` | Module builds. CRC-8, framing, stream recovery and round trips pass packet and stream vectors. Fuzz truncated and malformed inputs. | Merged in #2 |
| 2. Telegrams | `migration/radio` | ERP1, RPS, 1BS, 4BS, VLD, sender and destination IDs, status, teach-in, UTE replies, response and event metadata match the reference. | Merged in #3 |
| 3. Equipment profiles | `migration/eep` | Load all 57 profiles. Decode all 68 layouts and reproduce outbound frames, including command and direction selection. | Merged in #4 |
| 4. Communication | `migration/transport` | Serial and TCP support concurrent send and receive, cancellation, base ID and version requests, and teach-in handling. Test with simulated peers. | Merged in #5 |
| 5. Verification | `migration/testing` | Run compatibility, race, fuzz and benchmark checks. Record Linux ARM64 build results and a real serial device smoke test separately. | [Software checks passed](VERIFICATION.md). Hardware pending |
| 5. Automation | `migration/ci` | Run Go checks on migration PRs and retain Python checks during the transition. | Merged in #6 |
| 5. Usage | `migration/docs` | Compile examples for receiving a reading, sending a command and handling teach-in. Document the migration and any differences. | [Examples](https://github.com/yusufcanb/esp3/pull/7) tested locally |
| 6. Release review | `migration/golang` | Review the public API, hardware results and rollback path. Preserve the Python revision and seek approval for the final PR and release. | Planned |

## Reference behavior

The reference is [Python commit b3e37c3](https://github.com/yusufcanb/esp3/commit/b3e37c3ff4d439ed65607d9dadb03dd4c914b8f6).
It has 33 original tests. The baseline adds six tests in
[tests/test_compatibility.py](tests/test_compatibility.py).
The checked-in JSON files are independent of the test runner and can be
consumed directly by Go tests.

| File | Cases | What to compare |
| --- | ---: | --- |
| [packets.json](testdata/packets.json) | 19 | Full frame, type, data, optional bytes, radio metadata, UTE reply, response and event fields. Includes an opaque packet with 256 data bytes. |
| [streams.json](testdata/streams.json) | 9 | One parsing step on the input, including leading noise, incomplete input, both CRC errors, the next frame and remaining bytes. |
| [profiles.json](testdata/profiles.json) | 68 | One frame per EEP, direction and command combination. Compare 211 ordered fields including raw values, scaled readings, labels, descriptions and units. |
| [transmit.json](testdata/transmit.json) | 15 | Build a frame from raw data or from EEP values, addressing and learn mode. Compare every byte, including both checksums. |

Frame and data strings use uppercase hex. Device IDs use colon-separated hex
bytes. EEP names use hex RORG-FUNC-TYPE. Selectors and raw readings are JSON
numbers. Preserve boolean, string and numeric value types. Compare scaled
numbers with a small floating-point tolerance in Go. Compare wire bytes exactly.

The packet and transmit cases come from the original protocol tests plus a
synthetic long frame. The profile fixtures combine existing test frames with
synthetic payloads populated from the XML field offsets and ranges. Expected
readings were captured using the original Python decoder before editing the XML.
For example, the D2-14-41 case exercises a 17-bit illumination value of 70000 lx
and signed acceleration scales. The A5-09-09 case maps raw 102 to 800 ppm.
These are software examples. Real device verification remains open.

The original parser uses BeautifulSoup in HTML mode. It tolerates a stray comma
on the CO2 field and folds the capitalized latitude `Shortcut` attribute to
lowercase. The baseline corrects both in the shared XML. A strict XML test
checks every selector and ordered shortcut against the reference files.

## Reproduce the baseline

Run from the repository root with Python 3.11. The original tests depend on
`nose`, which imports the `imp` module removed in Python 3.12.

```sh
python3.11 -m venv venv
. venv/bin/activate
python -m pip install -r requirements.txt nose==1.3.7 pytest
python -m pytest -q
```

For a quick fixture-only check, run
`python -m unittest discover -s tests -p test_compatibility.py`.
The tests also replay each packet at every possible split between bytes.
They do not require a serial port or network connection.

To add a case, start with an input from the Python tests or construct a
synthetic frame. Use the reference commit to record the result of
`Packet.parse_msg`, `parse_eep` or `RadioPacket.create` as appropriate.
Check the wire bytes and decoded values independently before adding the case.
Never regenerate expected values from the Go implementation being evaluated.

## Go framing (Phase 1)

The module requires Go 1.22 or later. Framing uses the standard library. The
[runnable decoder example](decoder_test.go) reads a controller base ID request.
Choose an entry point according to who owns the input buffer.

- `esp3.Parse(buf)` returns a packet, the remaining bytes and an error. The
  packet refers to the input. On `io.ErrUnexpectedEOF`, retain the remainder
  and append more bytes before retrying. Copy fields before reusing the buffer.
- `esp3.NewDecoder(reader)` buffers an `io.Reader`. Reuse it across calls to
  `Decode()`. Each returned packet owns its data. A clean end of stream returns
  `io.EOF`. A frame cut short after sync returns `io.ErrUnexpectedEOF`.
- `Packet.MarshalBinary()` writes a complete frame to a new slice. It returns
  `esp3.ErrPacketTooLarge` above 65535 data bytes or 255 optional bytes.

Both entry points skip noise before sync. On `esp3.ErrHeaderCRC`, neither
trusts the advertised length. They resume scanning just after the false sync.
Two zero lengths return `esp3.ErrEmptyPacket` during encoding and decoding.
This intentionally tightens Python's permissive behavior to match the
[ESP3 reference sender and receiver](https://www.enocean.com/wp-content/uploads/Knowledge-Base/EnOceanSerialProtocol3-1.pdf#page=114).
Optional-only frames and unknown packet types remain supported.

On `esp3.ErrDataCRC`, both parsers retain a mismatching `0x55` checksum byte
as a possible next sync. A correct checksum of `0x55` is consumed normally.
Retry with the remainder from `Parse` or call `Decode` again on the same decoder.
A false sync can produce another header error before the next valid packet.

The decoder retains partial frames across temporary read errors. Retry on
the same stream to finish the frame. Repeated reads returning zero bytes and
no error eventually yield `io.ErrNoProgress`. The transport must configure
deadlines for blocking reads and use a new decoder when reconnecting.

Run the following checks from the module root. The race detector requires a
supported host with cgo enabled.

```sh
go test -cover ./...
go vet ./...
go test -race ./...
go test -run='^$' -fuzz='^FuzzDecode$' -fuzztime=15s
go test -run='^$' -fuzz='^FuzzRoundTrip$' -fuzztime=10s
```

The framing tests replay 102 frames from the packet, transmit and profile
files, 9 stream cases and all 591 packet splits. Matching the frame bytes
does not verify the interpretation of a radio telegram or sensor reading.

## Radio telegrams and controller messages (Phase 2)

Start with `Packet.Type` and use the matching view. The [radio example](radio_test.go)
extracts a sender ID, signal strength and payload. The [teach-in tests](teachin_test.go)
show the query and response paths.

| Method | Result |
| --- | --- |
| `Packet.Radio()` | ERP1 format, payload, sender, status, subtelegram count, destination, RSSI and security level |
| `Radio.Learn()` | Learn eligibility. RPS and VLD retain Python's always-eligible behavior. 1BS and 4BS use the learn bit. |
| `Radio.TeachInProfile()` | RORG, function, type and 11-bit manufacturer ID when advertised by 4BS or UTE |
| `Radio.UTE()` | Universal Teach-In query or response, channel, communication direction, requested action or result |
| `Radio.UTEResponse(sender, result)` | An addressed reply packet. The caller chooses the result. No transmission or pairing happens here. |
| `Packet.Response()` and `Packet.Event()` | Code, remaining data and optional bytes. Unknown codes are preserved. |

Payload and data slices share the input buffer. Copy them before reusing it.
`NewRadioPacket(rorg, payload, sender, destination, status)` copies payload
bytes and sets transmit defaults. Use `Broadcast` or an explicit destination.
`ParseID` accepts four hex bytes with or without colon separators.

Use `errors.Is` to distinguish `ErrPacketType` (wrong view) from `ErrInvalidData`
(malformed telegram). A failed view leaves the original packet intact.
The [ERP1 payload limits](https://www.enocean.com/wp-content/uploads/downloads-produkte/en/products/enocean_modules/tcm-515/user-manual-pdf/TCM-515-User-Manual-21.pdf#page=36)
are 1–14 data bytes for broadcast and 1–9 for addressed telegrams. An
[explicit ADT envelope](https://www.enocean.com/wp-content/uploads/Knowledge-Base/EnOceanSerialProtocol3-1.pdf#page=18)
requires a specific destination. The view keeps the inner RORG byte at the
start of `Payload`, checks the inner data length and rejects nested ADT.
RPS and 1BS require one data byte, 4BS four and UTE seven. Broadcast is
invalid as a sender. UTE command validation happens in `Radio.UTE()`.

### Compatibility decisions

- The [ESP3 optional field rules](https://www.enocean.com/wp-content/uploads/Knowledge-Base/EnOceanSerialProtocol3-1.pdf#page=10)
  allow omitted trailing fields. A missing destination defaults to broadcast.
  A partial destination ID is invalid. The view ignores extension bytes.
  `DBm()` reports no measurement for omitted RSSI or the transmit marker.
- Status always comes from the last ERP1 data byte. This keeps VLD status
  separate from security level. `RepeaterCount()` returns zero for the
  [do-not-repeat flag](https://enoceanwiki.atlassian.net/wiki/spaces/EKB/pages/539623618/ERP1+STATUS+Field+Encoding)
  and marks reserved codes invalid. Raw status remains available.
- Python defaults to learn mode even for UTE deletions and responses.
  Go excludes both and returns false for unknown formats.
- The [UTE control fields](https://www.enocean-alliance.org/wp-content/uploads/2020/07/EnOcean-Equipment-Profiles-3-1.pdf#page=25)
  distinguish queries, deletions and responses. Replies echo the query's
  communication direction and DB5 through DB0. Python always sets bidirectional
  mode. Go returns `ErrNoUTEReply` for replies and queries requesting no
  response. An acceptance must match the requested action.
- The tests replay the packet and transmit fixtures and verify the radio
  format of all 68 profile frames. Scaling sensor readings belongs to Phase 3.

Run `go test -run='^$' -fuzz='^FuzzTelegram$' -fuzztime=15s` in addition to the
framing checks above. Physical device verification is still pending.

## Equipment profiles (Phase 3)

Import `github.com/yusufcanb/esp3/eep` to use the 57 equipment profiles.
The [catalog package](enocean/protocol/catalog.go) embeds the same
[EEP.xml](enocean/protocol/EEP.xml) used by Python. The first lookup parses
it once. Profiles can be shared across goroutines. Code that only imports
`esp3` stays independent of the catalog.

The following example reads one known radio packet inside a function
returning an error. See the [runnable examples](eep/profile_test.go) for
decoding a CO2 measurement and building an actuator command.

```go
profile, err := eep.ParseProfile("D2-14-41")
if err != nil {
    return err
}
packet, err := esp3.NewDecoder(reader).Decode()
if err != nil {
    return err
}
radio, err := packet.Radio()
if err != nil {
    return err
}
readings, err := profile.Decode(radio)
if err != nil {
    return err
}
for _, reading := range readings {
    fmt.Println(reading.Shortcut, reading.Value, reading.Unit)
}
return nil
```

Reuse one decoder for the lifetime of a stream. In a continuous loop, dispatch
by type before decoding radio metadata and choose the configured profile
for each sender.

### Selecting and building messages

- `Decode` returns fields in XML order. Each reading contains `Shortcut`,
  `Raw`, `Value`, `Description` and `Unit`. Values are scaled `float64`
  measurements, `string` enum labels or `bool` status flags.
- Commands are inferred from the payload length and command bits.
  `DecodeWith(radio, eep.Selector{Command: 2})` also verifies the expected
  command. A5-20-01 needs an explicit `Direction` of 1 or 2 because the same
  payload can represent a valve report or a setpoint. Python defaults to
  the first layout when the selector is absent.
- `Encode` accepts an `eep.Transmission`. Supply the sender, destination
  (`esp3.Broadcast` for all receivers), selector and a map of values by
  shortcut. Set `Learn` for a 1BS or 4BS learn telegram. Set `Selector.Command`
  for command profiles. Go writes the command bits even if the XML defines
  them only at profile level. Use an integer for a range or repeated enum
  label. Named items also accept a unique, exact XML description.
- Unknown shortcuts, inconsistent commands, undefined enum codes and
  out-of-scale inputs fail explicitly. Unspecified fields start at zero.
  Supply a day and month, weekday or controller mode in layouts where
  these fields have no zero code.
  Check errors with `errors.Is` and `eep.ErrProfile`, `eep.ErrLayout`,
  `eep.ErrValue` or `esp3.ErrInvalidData`.

### Compatibility and checks

The catalog's VLD `bits` attribute counts bytes. D2-14-41 omits the length,
so the highest field offset and size determine its nine bytes. For D2-05-00
the one-byte and four-byte layouts use different command offsets. Fixed
length telegrams always use their ERP1 size.

Numeric encoding truncates like Python unless the input exactly matches
the decoded value of a neighboring integer tick. This preserves the
A5-38-08 timer at raw 21845 after decoding and re-encoding. Its zero code
means no time specified and returns exactly zero.

The [vector tests](eep/vectors_test.go) check all 211 fields in 68 layouts,
rebuild their payloads and declared status bits, and compare the 13
profile-based transmit frames byte for byte. Run the existing Go and Python
checks plus `go test ./eep -run='^$' -fuzz='^FuzzDecodeProfile$' -fuzztime=15s`.
Physical device testing remains pending.

## Serial and TCP communication (Phase 4)

Import `github.com/yusufcanb/esp3/transport`. Give each connection exclusive
use of a fresh controller stream with no outstanding commands or replies.
Close it before reconnecting. ESP3 responses carry no transaction ID, so
another sender's reply could otherwise be mistaken for the current one.

| Entry point | Behavior |
| --- | --- |
| `OpenSerial(path)` | Opens the device at 57600 baud, 8 data bits, no parity and one stop bit. |
| `DialTCP(ctx, address)` | Connects to a serial bridge using a host and port. |
| `NewConn(stream)` | Takes ownership of an accepted TCP connection or other full-duplex stream. Closing the stream must interrupt concurrent reads and writes. |
| `Receive(ctx)` | Returns the next radio telegram, event, unsolicited response or recoverable frame error. |
| `Send(ctx, packet)` | Writes a host request and waits for a successful controller reply. |
| `Request(ctx, packet)` | Also returns the response data and optional bytes. For a nonzero return code, it returns both the response and a `*transport.ControllerError`. |
| `BaseID(ctx)`, `Version(ctx)` | Read the controller's base ID and version details. A successful `CO_WR_IDBASE` invalidates the cached ID. |

For incoming TCP traffic, call `net.Listen`, accept a client and pass the
accepted `net.Conn` to `NewConn`. Bind the address explicitly. A reconnect
starts a new decoder and clears the cached base ID.

**Automatic teach-in is on by default**, matching the Python setting.
Use `transport.WithAutoTeachIn(false)` when opening a connection for passive
monitoring or manual replies. The following example reads controller details
without accepting teach-in queries.

```go
conn, err := transport.OpenSerial(path, transport.WithAutoTeachIn(false))
if err != nil {
    return err
}
defer conn.Close()
ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
defer cancel()
id, err := conn.BaseID(ctx)
if err != nil {
    return err
}
fmt.Println(id)
return nil
```

In automatic mode the original query is still delivered to `Receive`.
The worker uses the controller's base ID and accepts valid teach-in or
unspecified requests addressed to that ID or broadcast. It skips replies,
deletions, self-originated queries and queries requesting no response.
The [500 ms send window](https://www.enocean-alliance.org/wp-content/uploads/2020/07/EnOcean-Equipment-Profiles-3-1.pdf#page=26)
starts when the reader decodes the query. Time spent waiting behind another
command counts toward that limit. A late query expires without a radio reply.
The host can bound the write time, but the serial bridge and radio add
latency that must be checked on the actual device.
The controller can still acknowledge a timely write afterward. Deferred
automatic exchanges have a final deadline one second after the send window.
`Receive` reports automatic reply failures, including expired queries.
Applications maintain their own device registry.

### Concurrency and recovery

- One reader keeps processing radio packets and events during commands.
  Requests run one at a time, including automatic replies.
  Consume incoming packets continuously. The queues hold 128 incoming
  results and 16 pending teach-in requests. Overflow closes the stream with
  `transport.ErrQueueFull` and leaves buffered results available.
- The [ESP3 response window](https://www.enocean.com/wp-content/uploads/Knowledge-Base/EnOceanSerialProtocol3-1.pdf#page=14)
  is 500 ms after a successful write. A valid
  [`COMMAND_ACCEPTED`](https://www.enocean.com/wp-content/uploads/Knowledge-Base/EnOceanSerialProtocol3-1.pdf#page=102)
  defers completion until the final response. The reader accepts a one-byte
  flag or a flag followed by a two-byte estimate. Use a context deadline
  to bound the entire operation, including the write and any deferred work.
- Canceling a receive or a queued request leaves the connection usable.
  A write error, missing acknowledgement or cancellation of an active
  exchange closes it. This prevents a late response from satisfying a new
  request. Reconnect after a terminal error. A header or data CRC error or
  empty frame is recoverable by calling `Receive` again.

### Dependencies and verification

Serial support uses `golang.org/x/sys` for operating system calls. On Linux,
macOS, FreeBSD and OpenBSD, the `unix` package configures the terminal while
Go's poller handles nonblocking I/O. On Windows, the `windows` package
provides overlapped I/O and `CancelIoEx` to interrupt blocked reads and
writes before releasing the handle. TCP, framing and profile logic use the
standard library. Other platforms can supply a compatible stream to `NewConn`.

Run `go test -race -count=5 ./transport` in addition to the earlier checks.
The [connection tests](transport/conn_test.go) use loopback TCP and in-memory
peers. The [Linux serial test](transport/serial_linux_test.go) exercises a
pseudo-terminal, including cancellation with a full output buffer. Real
serial devices and over-the-air teach-in remain to be verified in Phase 5.

## Release review (Phase 6)

The [release review](RELEASE_REVIEW.md) covers the public API, consuming
the module outside this repository, hardware checks and recovery of the
original Python revision. The release recommendation is pending hardware
results and maintainer approval.
