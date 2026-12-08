## What this changes

<!-- What a user or contributor will notice, and why. Link the issue it closes. -->

## Checks

- [ ] `task check` passes (lint, tests, race, licences)
- [ ] A test sits next to any filter, envelope, store or contracts change
- [ ] A change a user would notice has a line under Unreleased in `CHANGELOG.md`
- [ ] The HTTP API under `/v1` only gained something: no existing expectation in `internal/server/contract_test.go` changed, and `website/src/content/docs/http-api.md` describes what was added
- [ ] `--json` output and exit codes are unchanged, or the change is noted in `docs/architecture.md`
