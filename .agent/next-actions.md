# Next Actions (in order)

1. Android lint report review; commit Android client (apps/android) + OpenAPI + engine route fix.
2. Docs: README, ARCHITECTURE, SECURITY (threat model), API, DEPLOYMENT, CONTRIBUTING, CHANGELOG, ROADMAP, TASKS.
3. Docker verification: check Docker disk location first; `docker compose build` + `up`, smoke test /healthz,/readyz.
4. Terraform validate / Ansible syntax check (download binaries into .toolchains).
5. CI: add osv-scanner job + Android lockfile; keep jobs independent.
6. Optional if time: Android emulator smoke test (needs WHPX), MSI service registration, desktop per-app split.
7. Final full test run, release checksums file, final commit, final report (Section 24).
