# Phase 5 verification

These results cover the Go port through [PR #5](https://github.com/yusufcanb/esp3/pull/5)
and the tests on `migration/testing`. They were collected on Linux amd64.
The Python reference, four JSON fixture files and shared EEP catalog are unchanged.

## Software checks

| Check | Result |
| --- | --- |
| Python 3.11 reference | 39 tests and 702 subtests passed |
| Go 1.22.12 and 1.26.12 | Tests and vet passed |
| Go 1.26.12 race detector | Full suite and five consecutive transport runs passed |
| Fuzzing | Four bounded runs passed for framing, round trips, radio telegrams and profile decoding |
| Controller integration | 68 layouts, 211 readings and one interleaved base ID response passed |
| Linux ARM64 | Module and test binaries cross-compiled with cgo disabled. Execution on ARM64 is pending |
| Serial and TCP simulations | Linux pseudo-terminal, in-memory peers and loopback TCP passed |
| Physical controller | **Pending.** No serial controller was attached |

The [integration test](eep/transport_test.go) feeds the 68 reference frames
through one connection in 13-byte fragments. It places a base ID response
between the two halves, closes the peer and checks the order, wire bytes
and field values of every queued telegram. This exercises the path from
transport through framing and radio interpretation to profile decoding.

The [first hosted run](https://github.com/yusufcanb/esp3/actions/runs/50490877112)
also identified a platform-dependent A5-38-08 timer error on macOS ARM64.
Combining multiplication and addition into one instruction changed a
round trip from tick 21845 to 21844. [PR #6](https://github.com/yusufcanb/esp3/pull/6)
rounds the product before addition to match Python. The corrected code
passed the [macOS retest](https://github.com/yusufcanb/esp3/actions/runs/50491418489).
The reference readings remain unchanged.

Run the [Python baseline](MIGRATION.md#reproduce-the-baseline) first. Then run
these commands from the module root, once with the minimum Go version and
again with the current toolchain. The race detector needs a supported host
with cgo enabled. Fuzz durations bound the search and can be extended.

```sh
go version
go mod verify
go vet ./...
go test -count=1 ./...
go test -race -count=1 ./...
go test -race -count=5 ./transport
go test . -run='^$' -fuzz='^FuzzDecode$' -fuzztime=15s -parallel=2
go test . -run='^$' -fuzz='^FuzzRoundTrip$' -fuzztime=10s -parallel=2
go test . -run='^$' -fuzz='^FuzzTelegram$' -fuzztime=15s -parallel=2
go test ./eep -run='^$' -fuzz='^FuzzDecodeProfile$' -fuzztime=15s -parallel=2
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ./...
out=$(mktemp -d)
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go test -c -o "$out/" ./...
```

## Benchmark baseline

```sh
go test -run='^$' -bench=. -benchmem -benchtime=250ms -count=5 -cpu=1 ./...
```

Medians of five runs on Go 1.26.12, Linux amd64, Intel Xeon Platinum 8370C.
The benchmark uses one logical Go processor. Scheduling and CPU load affect
timings. Compare repeated runs on the same host before drawing conclusions.

| Operation | ns/op | Bytes allocated/op | Allocations/op |
| --- | ---: | ---: | ---: |
| Parse 24-byte temperature frame | 827 | 0 | 0 |
| Marshal temperature frame | 849 | 24 | 1 |
| Parse 264-byte frame with 256 data bytes | 7,444 | 0 | 0 |
| Marshal 264-byte frame | 6,592 | 288 | 1 |
| Create a stream decoder and read 68 frames | 63,445 | 5,800 | 71 |
| Decode eight D2-14-41 readings | 2,049 | 720 | 9 |
| Encode one addressed D2-01-01 command | 1,581 | 96 | 7 |

Fixture loading and profile lookup happen outside the timed loops. The stream
benchmark measures framing only. The profile benchmarks start with a radio
telegram or transmission and exclude serial I/O and network latency.

## Physical controller check

Use an idle ESP3 device with exclusive access. Set the port only for this
command. The [smoke test](transport/hardware_test.go) disables automatic
teach-in, reads the version and base ID, and closes the stream. It sends
no pairing replies or actuator commands. A normal test run skips this check
when `ESP3_TEST_SERIAL_PORT` is unset. Use `-count=1` to avoid cached results.

```sh
ESP3_TEST_SERIAL_PORT=/dev/ttyUSB0 go test -v -count=1 -timeout=15s -run='^TestSerialController$' ./transport
```

Replace the example path with the actual port. Confirm the named test reports
`PASS`. Record the controller model, firmware, host OS, Go version and outcome
without including the base ID, chip ID or raw device logs. A skipped test,
a successful build or a simulated peer leaves this item open.

Separately verify receiving a known sensor reading and pairing a test device
on an isolated setup. Record whether the radio reply reaches the device in
time. Host-side tests cannot measure over-the-air latency.
