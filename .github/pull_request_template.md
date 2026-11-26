## What this changes

<!-- One or two sentences. Link the issue it closes, if any. -->

## Why

<!-- The operational reason, not just the implementation detail. -->

## How it was tested

- [ ] `make test` (or `go test ./...`)
- [ ] `make test-race`
- [ ] `make lint-web`, `make test-web`, typecheck, production build
- [ ] Manual check in the running application

If the change touches RouterOS commands: describe the mock fixtures used and
which part still needs a real router (see `docs/testing.md`).

## Checklist

- [ ] No credentials, real addresses, serial numbers or configuration exports in
      the diff or the test fixtures
- [ ] New UI strings exist in both `web/src/i18n/en.ts` and `ru.ts`
- [ ] Migrations are appended, not edited
- [ ] `gofmt` clean, `go vet` clean
- [ ] Documentation updated where behaviour or configuration changed
