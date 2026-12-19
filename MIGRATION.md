# ESP3 migration to Go

The goal is an independent Go module at `github.com/yusufcanb/esp3`. Consumers
should be able to read and write EnOcean telegrams without a Python runtime.
The Python package stays available during the port.

**Current step — Phase 2.** [Go framing](https://github.com/yusufcanb/esp3/pull/2)
has merged. Radio telegrams, controller responses and events are ready for
review on `migration/radio`. Equipment profiles and transports remain planned.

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
| 2. Telegrams | `migration/radio` | ERP1, RPS, 1BS, 4BS, VLD, sender and destination IDs, status, teach-in, UTE replies, response and event metadata match the reference. | Ready for review |
| 3. Equipment profiles | `migration/eep` | Load all 57 profiles. Decode all 68 layouts and reproduce outbound frames, including command and direction selection. | Planned |
| 4. Communication | `migration/transport` | Serial and TCP support concurrent send and receive, cancellation, base ID and version requests, and teach-in handling. Test with simulated peers. | Planned |
| 5. Verification | `migration/testing` | Run compatibility, race, fuzz and benchmark checks. Record Linux ARM64 build results and a real serial device smoke test separately. | Planned |
| 5. Automation | `migration/ci` | Run Go checks on migration PRs and retain Python checks during the transition. | Planned |
| 5. Usage | `migration/docs` | Compile examples for receiving a reading, sending a command and handling teach-in. Document the migration and any differences. | Planned |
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

The module requires Go 1.22 or later and uses the standard library. The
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

## Proposed API for later phases

Use three packages. Dependencies point from `eep` and `transport` into `esp3`.
The core stays independent of the profile catalog and serial driver.

| Package | Proposed surface | Python behavior covered |
| --- | --- | --- |
| `eep` | `ParseProfile("D2-14-41")`, `Profile.Decode(radio)`, `Profile.Encode(...)` | Profile selection by RORG, function, type, direction and command. Return ordered readings with shortcut, raw value, value, description and unit. |
| `transport` | `OpenSerial(path)`, `NewConn(io.ReadWriteCloser)`, `Receive(ctx)`, `Send(ctx, packet)`, `Close()` | 57600 baud serial and TCP via `net.Conn`. A controller request must preserve unrelated incoming telemetry. |

This proposed example requires the Phase 3 profile API. It reads a single
known radio packet inside a function returning an error.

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

### Open decisions

1. **Profile catalog.** Embed the shared XML once with `go:embed`. While
   Python still uses `enocean/protocol/EEP.xml`, a small Go package in that
   directory can expose the embedded data to `eep`. Keep the core independent
   of this package.
2. **Teach-in policy.** Python answers UTE queries automatically by default.
   Propose explicit opt-in for automatic replies in Go. Preserve the ability to
   build the same reply bytes manually. Confirm this default before Phase 4.
