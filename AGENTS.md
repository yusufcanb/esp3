# Working on ESP3

Read [MIGRATION.md](MIGRATION.md) for the current phase, proposed API and
verification commands. This repository owns the protocol library. Keep
application configuration, databases and dashboards in the consuming projects.

## Git workflow

- Use the `migration/` prefix for **every** new branch.
- Base phase branches on `migration/golang` and target that branch in pull
  requests. Keep each change focused on its phase.
- Leave `master` and downstream submodule pins unchanged during the port.
  Wait for review before merging. Do not publish a release as part of a phase.
- Update the progress table when a phase reaches its acceptance criteria.
  Distinguish proposals from decisions the maintainer has approved.

## Independent review before every pull request

- Before opening any PR, including a draft, ask a fresh subagent that did
  not author the changes to review the complete diff against its target branch.
  Include the tests and any relevant compatibility or protocol requirements.
- Resolve blocking findings, add regression tests for confirmed bugs and
  rerun the affected checks. Have an independent subagent review the revised
  diff before opening the PR or pushing follow-up changes to an open PR.
- Summarize the review, fixes, remaining risks and verification in the PR.
  If independent review is unavailable, report the blocker and wait to open
  the PR. The maintainer still decides when to merge.

## Compatibility

- Keep the Python package runnable while it serves as the reference.
- Treat `testdata/*.json` as fixed expectations. Investigate differences before
  changing a vector. Document the source and reason for any correction.
- Keep one EEP catalog. Check the Python readings and strict XML parsing when
  changing `enocean/protocol/EEP.xml`.
- Preserve wire bytes, field order, units, enum labels and value types. Use
  synthetic IDs for new examples and omit private device data.

## Go development

- Keep the core usable with ordinary Go readers and writers. Isolate serial
  drivers and network connections from packet parsing.
- Validate lengths and checksums before indexing data. Return errors for
  malformed input. Test fragmented, concatenated and corrupted frames.
- Prefer the standard library. Explain any new runtime dependency in the PR.
- Format Go changes with `gofmt`. Once the module exists, run `go test ./...`,
  `go vet ./...` and `go test -race ./...` on a supported host. Run the Python
  checks in MIGRATION.md while maintaining compatibility.
- Report which checks ran and distinguish simulated traffic from hardware tests.
