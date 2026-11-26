# Contributing to AshTik Manager

Thanks for taking the time to help. This project is a tool for network
administrators, so predictable behaviour and honest failure modes matter more
than feature count.

## Before you start

- For a bug: open an issue with version, deployment (Docker/LXC), RouterOS
  version and model, and what you expected to see.
- For a feature: open an issue first. The scope of the first release is defined in
  [ROADMAP.md](ROADMAP.md); features that belong to a later phase are still
  welcome, but say what the use case is.
- For a security problem: do **not** open an issue — follow
  [SECURITY.md](SECURITY.md).

## Development setup

Requirements: Go (see `go.mod`), Node.js 24+, npm, and optionally Docker for the
container build.

```bash
make web        # build the SPA into webassets/dist
make build      # ./bin/ashtik with the embedded UI
make run        # http://127.0.0.1:8080 with state under ./tmp

# frontend iteration: run the API and Vite side by side
go run ./cmd/ashtik serve        # :8080
make dev-web                     # :5173, proxies /api
```

The first start writes a setup token to `tmp/data/setup.token`.

## Checks before a pull request

```bash
make fmt        # gofmt + go mod tidy, both must be clean afterwards
make vet
make test
make test-race
make lint-web
make test-web
cd web && npm run typecheck && npm run build
```

CI runs the same set plus `golangci-lint`, `govulncheck`, secret scanning and a
container build.

## Code rules

**Go**

- Dependencies point inward: `server` → services → `database`/`routeros`. A
  service package never imports the HTTP layer.
- Every state-changing RouterOS operation is a named method with a fixed command
  template and validated arguments. Never build a command from request data.
- New business logic gets a test against `internal/routeros/mock`, not against a
  live router. Mock tests are never described as hardware verification.
- Return typed errors from `internal/routeros` (`ErrAuth`, `ErrHostKey`,
  `ErrTimeout`, `ErrNetwork`, `ErrRouterOS`) so callers can react correctly.
- Wrap errors with context (`fmt.Errorf("...: %w", err)`), log once at the
  boundary, never log secrets.
- Timeouts and `context` cancellation are mandatory for anything that can block.

**SQL**

- Parameterised queries only.
- Migrations are forward-only and append-only: add `000N_*.sql`, never edit a
  released file.
- New queries go through the repository layer of the owning package.

**Frontend**

- No interface string outside the i18n catalogues; add both `en.ts` and `ru.ts`.
- Design tokens from `src/styles/tokens.css`; no ad-hoc colours, no emoji as icons.
- Keep the table on a hot path cheap: keyed rows, no full re-render on a metric
  tick, no scroll reset.
- Respect `prefers-reduced-motion`.

**Commits**

Small, focused commits with a conventional prefix (`feat:`, `fix:`, `docs:`,
`test:`, `build:`, `ci:`, `refactor:`, `style:`, `chore:`) and a body explaining
*why* when the change is not obvious.

## Adding a device capability

1. Add the command template to `internal/routeros/client.go`.
2. Parse the output in `internal/routeros/parse.go` into a typed struct.
3. Extend a fixture in `internal/routeros/mock/fixtures.go` — realistic output,
   including the fields that are missing on cheaper models.
4. Add a parser test and a mock-driven service test.
5. Expose it through a handler and a typed frontend model.
6. Mark it `(hardware)` in [ROADMAP.md](ROADMAP.md) if it must be confirmed on a
   real router.

## Releasing

Maintainers only. The release workflow publishes to GHCR on a tag; the repository
and releases are not published without the owner's explicit approval.

1. Update `CHANGELOG.md` and `internal/version/version.go`.
2. Verify `make check` and the container build.
3. Tag `vX.Y.Z` and push the tag — CI builds `linux/amd64` and, once confirmed,
   `linux/arm64`.

## License

Contributions are accepted under the MIT license (see [LICENSE](LICENSE)).
