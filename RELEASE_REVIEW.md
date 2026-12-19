# ESP3 Go release review

**Recommendation — hold the release until the hardware checks are recorded.**
The Go library is ready for software integration testing. A physical controller,
a known sensor and an isolated teach-in trial are still needed. This review
does not switch `master`, change a consumer pin or publish a version.

## Public API

The module path is `github.com/yusufcanb/esp3`. Go 1.22 is the minimum.
The [examples in #7](https://github.com/yusufcanb/esp3/pull/7) use all three
application packages without a Python runtime.

| Package | Contract to preserve | What a caller must handle |
| --- | --- | --- |
| `esp3` | `Parse` returns the packet and remaining input. `Decoder.Decode` returns owned data. `MarshalBinary` rebuilds a frame with both checksums. | `Parse` and packet views share backing slices. Copy data before reusing a buffer. Resume after CRC errors with the remainder or the same decoder. |
| `eep` | `ParseProfile` returns an immutable profile. `Decode` preserves XML order, units and the `float64`, `string` or `bool` type of each value. | Use `DecodeWith` for direction on A5-20-01. Supply the selector when encoding a command. Check for invalid values and missing fields. |
| `transport` | `OpenSerial`, `DialTCP` and `NewConn` own a stream. `Send` waits for controller acknowledgement. `Request` also returns response bytes. | Give the connection exclusive use, set deadlines and keep draining `Receive`. Reconnect after canceling an active exchange. Confirm physical actions separately. |

Automatic Universal Teach-In replies default to **on**, as in Python.
Use `transport.WithAutoTeachIn(false)` for passive monitoring or manual
acceptance. Applications remain responsible for their device registry.

The fourth importable package, `enocean/protocol`, exposes `Catalog() string`
to share the embedded XML. Use `eep` for application code. Before promising a
stable API, decide whether to support direct access to the XML long term.
The serial implementation is the only part that needs `golang.org/x/sys`.

## Software evidence

- The [integrated timer fix](https://github.com/yusufcanb/esp3/actions/runs/50493782737),
  [examples](https://github.com/yusufcanb/esp3/actions/runs/50521755606)
  and [verification tests](https://github.com/yusufcanb/esp3/actions/runs/50521777840)
  each passed on Linux amd64, macOS and Windows, with Python 3.11 on Linux.
- A separate module loaded a local Go module ZIP from a file proxy and ran
  the three examples on Go 1.22.12 and 1.26.12. Both also ran offline from
  `vendor`, including the embedded profile catalog. This used a local test
  version. Public distribution remains untested.
- Run `bash scripts/check-go-consumer.sh` on Linux to reproduce the
  [vendoring check](scripts/check-go-consumer.sh) in CI. It uses a temporary
  module with a local replacement, vendors the dependencies, then disconnects
  the checkout. The profile vectors and connection tests run from that module
  with an empty module cache and the proxy disabled.
- The [migration workflow](.github/workflows/migration.yml) checks the native
  Linux ARM64 toolchain and runs vet and tests there. Check the job on the
  proposed release commit. A successful cross-build alone cannot establish
  runtime behavior.
- CI also unpacks the Python source distribution and reruns the six
  compatibility tests there. The [manifest](MANIFEST.in) includes the four
  JSON files that these tests read from disk.

## Physical checks still open

Use the [verification procedure in #8](https://github.com/yusufcanb/esp3/blob/8ac388d6c6e6db4a06453822255b80deb1b01f33/VERIFICATION.md#physical-controller-check)
on a checkout containing the smoke test. Use an idle controller with
exclusive access. Substitute its serial path for the example below.

```sh
test -f transport/hardware_test.go &&
  ESP3_TEST_SERIAL_PORT=/dev/ttyUSB0 go test -v -count=1 -timeout=15s -run='^TestSerialController$' ./transport
```

1. Confirm `TestSerialController` itself reports `PASS`. It reads version
   and base ID with automatic replies disabled. A skip leaves this open.
2. With automatic replies still disabled, compare the value and unit of a
   known sensor reading against the Python reference for the same frame.
3. On an isolated setup with a test device, enable automatic replies and
   confirm successful pairing at the device. Host send time alone cannot
   establish over-the-air timing.

Record the tested commit, controller model, firmware, host OS and architecture,
Go version and outcomes. Omit device IDs and raw logs.

## Python recovery

The original Python [commit](https://github.com/yusufcanb/esp3/commit/b3e37c3ff4d439ed65607d9dadb03dd4c914b8f6)
is still pinned by the downstream submodule. The following detached checkout
reproduced the exact tree and passed all 33 original tests locally with
Python 3.11. Use a fresh directory and the dependencies from the
[baseline instructions](MIGRATION.md#reproduce-the-baseline). Start from a
full clone or fetch the pinned commit first if your checkout is shallow.

```sh
set -e
pin=b3e37c3ff4d439ed65607d9dadb03dd4c914b8f6
test "$(git rev-parse "$pin^{tree}")" = ba505dd7cf28aa4c490f795199b699f834493b49
git worktree add --detach ../esp3-python "$pin"
cd ../esp3-python
python -m pytest -q
```

Keep the Python commit reachable when integrating the port. If a consumer
has switched and must roll back, redeploy its previous Python build with
that pin. Restore the consumer revision as well as its dependency. A Go
binary cannot use the Python checkout as a drop-in module. Fix a published
Go version with a new version and leave existing tags in place.

## Before publishing

- Confirm the combined examples, verification and release review pass on
  `migration/golang`. Review the complete diff against `master` independently
  and request maintainer approval for the final PR. Check the separate
  [legacy Python jobs](.github/workflows/python-package.yml) on that PR.
- Agree on the version and obtain release approval separately. The existing
  [Python publisher](.github/workflows/python-publish.yml) listens for
  `release.created` and attempts a PyPI upload. For a Go-only publication,
  use an approved [module tag](https://go.dev/doc/modules/publishing).
  Keep GitHub Release creation separate until the Python trigger is addressed.
- Verify the approved tag from a fresh consumer module without a local
  replacement. Coordinate any downstream switch in its own reviewed change.
