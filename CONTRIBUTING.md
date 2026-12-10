# Contributing

## Workflow

1. Create a branch from `main` (`feat/…`, `fix/…`, `docs/…`).
2. Keep changes focused; update tests and documentation in the same change.
3. Run the checks below locally; CI runs the same jobs (Go, web, desktop matrix, Android, security).
4. Open a pull request describing the behaviour change, how it was tested and any security impact.

Commit messages: imperative summary line (≤ 72 characters) with a scope prefix when useful
(`backend:`, `networking:`, `android:`, `web:`, `desktop:`, `infra:`, `docs:`).

## Local checks

```powershell
. .\scripts\devenv.ps1                       # caches under .cache/, loads .env.test
gofmt -l backend networking                  # must print nothing
go vet ./...
go run honnef.co/go/tools/cmd/staticcheck@latest ./...
go test ./...                                # needs the test PostgreSQL/Redis containers
pnpm -r typecheck; pnpm -r test; pnpm --filter @patrik/web build
cargo test --manifest-path apps/desktop/src-tauri/Cargo.toml
cd apps/android; ./gradlew testDebugUnitTest lintDebug
```

Test containers used by the integration tests:

```powershell
docker run -d --name patrik-test-pg -e POSTGRES_USER=patrik -e POSTGRES_PASSWORD=<pw> -e POSTGRES_DB=patrik -p 127.0.0.1:55432:5432 postgres:17-alpine
docker run -d --name patrik-test-redis -p 127.0.0.1:56379:6379 redis:7-alpine
# .env.test: PATRIK_TEST_DATABASE_URL, PATRIK_TEST_REDIS_URL, PATRIK_XRAY_BIN (gitignored)
```

## Rules

- **No secrets in the repository.** Use `.env` (ignored), CI secrets or a secrets manager. Keystores,
  certificates and `keystore.properties` are ignored by Git; keep it that way.
- **Never log credentials, tokens, private keys or full client IP addresses.**
- **Do not weaken security controls to make a test pass.** Fix the cause or document the limitation.
- **Do not claim what is not verified.** Update TASKS.md with the real verification status.
- Database changes: add a new numbered migration in `backend/internal/store/migrations`; never edit an
  applied migration.
- API changes: update `backend/internal/api/openapi.yaml` (the route-coverage test fails otherwise),
  `packages/api-client` types and `API.md` if conventions change.
- Routing / leak logic changes must keep the Go engine (`networking/engine.Routes`) and the Android
  planner (`TunnelPlanner`) behaviour identical and covered by tests on both sides.
- User-facing strings: add English and Persian (`packages/i18n`, Android `values` / `values-fa`).
- New dependencies need a reason; prefer the standard library. Lockfiles must be updated in the same
  change (Android: `./gradlew :app:dependencies --write-locks`).

## Code style

Go: `gofmt`, small packages, errors wrapped with context, `log/slog`. TypeScript: strict mode,
components in `packages/ui` when shared. Kotlin: official style, coroutines with structured
concurrency, no blocking calls on the main thread. Rust: `cargo fmt`, no `unwrap()` on user input.
