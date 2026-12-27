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

| package | rule | what |
|---|---|---|
| [`testwait`](testwait) | X-TEST | a test waits for a state or an event, never a sleep; a wait ends at the test's own deadline, so a busy box is slow, not failed |
| [`testlint`](testlint) | X-TEST | a check a repo runs from one test: no `time.Sleep`, no go tool, no wall-clock deadline, no failing `Within` in `*_test.go` (rules `sleep`, `gotool`, `timer`, `within`) |

### testwait

```go
import "github.com/iodesystems/std/testwait"

v := testwait.Recv(t, "the first event", 0, events)           // an event, to the test's deadline
testwait.Until(t, "the file to exist", 0, func() bool { ... })  // a state with no event
ctx := testwait.Ctx(t)                                          // a call's context, same deadline
```

### testlint

```go
// tools/testlint/testlint_test.go
package testlint

import ("testing"; "github.com/iodesystems/std/testlint")

func TestTestlint(t *testing.T) {
	testlint.Check(t, testlint.Config{Root: "../..", Allow: "allow.txt"})
}
```

`allow.txt` lists reviewed exceptions, `rule file [func]  # why`; a line
that says why its timer is not a failure deadline carries
`// testlint:timer <reason>`. `Config.Rules` picks rules, `Config.WaitPkgs`
names a wait package of a repo's own; `Scan` and `Inspect` give the
findings without a test.

Next, from dun: `fsx`, then `logsetup`, `metrics`, `retry`.
