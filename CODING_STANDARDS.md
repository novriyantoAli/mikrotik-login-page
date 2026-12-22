# Coding standards

Judgement calls a reviewer enforces that no linter can. Mechanical rules —
formatting, imports, line length, types, banned APIs — are enforced by
`make lint` and `make typecheck` (`.golangci.yml`, ESLint, Prettier, `tsc`);
do not restate them here. Domain vocabulary is `GLOSSARY.md`; decisions are
`docs/adr/`.

## Shared rules live in one helper

When two list or search surfaces implement the same rule — pagination clamping,
Phone Number canonicalisation, the WIB half-open day window, mapping a refused
filter onto the field the operator typed — the second copy is a bug waiting to
drift. Extract the rule into one helper both call; each surface supplies only what
differs (its field names, its prefix on a refused field).

- Smell: two services each clamp the page bounds and parse the window, and two
  day-error helpers differ only by a prefix.
- Fix: one helper pair both call.

## A route is documented where its siblings are

Every new admin route gets a row in the Routes table of `admin/README.md`, and
every new domain a bullet in that file's Domains list. The table is how an
operator — and the next agent — finds the surface; a route that exists only in
code is a route nobody can discover.

- Smell: a screen ships while the Routes table still stops at the previous route.
