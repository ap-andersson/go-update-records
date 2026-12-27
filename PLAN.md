# Plan

## Decisions

- Final image is distroless (`static-debian13:nonroot`): small, non-root, no shell.
- Invalid configuration exits with an error. Temporary failures are logged and retried at the next interval.
- Only existing A records are updated. If a host has several, all of them are.
- `GLESYS_TTL` keeps its default of 300; the README was corrected to match.
- Pull requests publish images tagged only with the commit hash (`sha-1a2b3c4`), except from forks.

## Done (2026-12-27)

- [x] Update Go, Go modules (including glesys-go v7 to v8) and GitHub Actions
- [x] Fix the bugs found in the review
- [x] Smaller Docker image
- [x] Clean shutdown on SIGINT/SIGTERM
- [x] Tests, also run in CI before the image is built
- [x] Rewrite README

## Later

- IPv6 (AAAA records)
