# iodesystems/std

The reference code for the iodesystems canon
([IodeSystems/doc](https://github.com/IodeSystems/doc), `patterns/stdlib.md`):
each package implements a canon rule that several repos would otherwise
hand-roll, and the rule names its package.

- **Go:** `go get github.com/iodesystems/std/<pkg>@vX.Y.Z`. Versions are the
  repo's tags (`v0.x` until three repos have adopted it).
- **TS:** `pnpm add @iodesystems/<name>`, from `ts/packages/<name>`, each
  with its own version and tag (`ts/<name>@X.Y.Z`).

Rules for what goes in (STD-1..6, in the canon): a package is earned (a
canon rule and three hand-rolled copies, or one copy that fixed a defect
the others still have), a leaf (standard library dependencies, no init side
effects, no globals), versioned, adopted by each repo on its own schedule,
and its breaking changes cascade to its callers in order.

## Packages

None yet. First, from dun: `testwait` and `testlint` (X-TEST), then `fsx`,
`logsetup`, `metrics`, `retry`.
