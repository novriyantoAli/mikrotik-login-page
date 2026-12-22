# AGENTS.md

Navigation pointers for this repo. Read the pointed-at file when its branch
fires; do not restate it here.

## Domain language

`GLOSSARY.md` is binding: Package, Active Period, Phone Number, PIN, Transaction,
Extend, Admin Panel. Use its terms and avoid the ones it lists as alternatives.

## Where things live

- Architecture decisions: `docs/adr/` (start at `docs/adr/README.md`).
- Specs: `docs/prd/` — `docs/prd/admin-panel.md` is the Admin Panel plan.
- Backend conventions (layering, config, test harness): `backend/README.md`.
- Admin Panel conventions and routes: `admin/README.md`.
- Purchase app conventions: `frontend/README.md`.
- Shared contract fixtures: `contracts/README.md`.
- The `skill backend` / `frontend-ddd-sveltekit` references in those READMEs name
  the team's external skill docs, not files in this repo.

## Checks before pushing

Run the repo's own commands, not ad-hoc ones:

- `make install` — deps plus the Go tools (`golangci-lint`, `gofumpt`, `swag`).
- `make lint` — lint and typecheck every part; CI's lint job runs this.
- `make typecheck` — typecheck every part.
- `make test` — every suite except the compose e2e (`make test-e2e`).

A pre-push hook runs `make lint`. Enable it once per clone:
`git config core.hooksPath .githooks`. `git push --no-verify` skips it.

## Branch and PR

Work lands on `main` via pull request. Feature branches are named
`feat/<issue>-<slug>`; to review one, diff against its merge-base with `main`.
