// Package testlint keeps waits on time, and the go tool, out of a module's
// tests: the canon's X-TEST rule (github.com/IodeSystems/doc,
// patterns/stdlib.md), moved here from dun's tools/testlint, where the
// rules were set. A repo runs it from one small test of its own:
//
//	func TestTestlint(t *testing.T) {
//		testlint.Check(t, testlint.Config{Root: "../..", Allow: "allow.txt"})
//	}
//
// It parses every *_test.go under Root with go/parser (no build, no type
// check) and reports each use with file:line through t.Errorf. The rules
// (Carl, 2026-12-11, and 2026-12-26):
//
//   - Sleep ("sleep"): time.Sleep. "we want to drop out all time.Sleep,
//     right? bad in test." A test waits for the event it means (a channel,
//     testwait's poll of a state, an injected clock), never for a stretch
//     of time that is enough on a quiet box and too little on a loaded one.
//
//   - GoTool ("gotool"): exec.Command or exec.CommandContext running "go"
//     (or a path ending in /go). "We should NOT build binaries in test." No
//     test runs go build, go install, go run, go test or any go command.
//     What a test runs of its own module is the test binary run again, as
//     the program (by its name, or an env switch). Running an already-built
//     binary to check it is fine.
//
//   - Timer ("timer"): a wall-clock deadline. "busy systems are allowed to
//     be sluggish": a test fails on a wrong state or a hang, never on a slow
//     state, and the hang is bounded by go test -timeout. So no time.After,
//     context.WithTimeout or context.WithDeadline (other than at
//     testwait.Deadline), and no conn Set*Deadline(time.Now().Add(...)),
//     unless the line says why it is not a failure deadline, in a
//     `// testlint:timer <reason>` comment: a window that proves nothing
//     happens, a product timeout under test, a fake's own pacing, a grace
//     before a kill in cleanup. A wait for a state uses testwait (Until,
//     Eventually, Recv, After, Ctx, Deadline), which ends at the test's
//     deadline.
//
//   - Within ("within"): `if !testwait.Within(d, ok) { t.Fatal(...) }`
//     fails a slow state; it is testwait.Eventually(t, ok).
//
// A use with truly no other way is listed in the allow file, with why:
//
//	# comment
//	rule file [func]  # why
//
// rule is a rule's name above; file is from Root, with slashes; func is
// the enclosing top-level function, left out for one at file level. An
// entry that matches nothing is reported, so the file never outlives its
// exceptions.
//
// A repo that wants only some rules names them in Config.Rules (the Rule
// constants); Scan and
// Inspect give the findings without a test, for a tool of its own.
package testlint

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Rule is a check's name, as findings and allow-file entries spell it.
type Rule string

// The rules (the package doc says what each forbids and why).
const (
	Sleep  Rule = "sleep"
	GoTool Rule = "gotool"
	Timer  Rule = "timer"
	Within Rule = "within"
)

// All is every rule, in the order the package doc gives them.
func All() []Rule { return []Rule{Sleep, GoTool, Timer, Within} }

// TestwaitPkg is this module's testwait, the wait package the timer and
// within rules know by default.
const TestwaitPkg = "github.com/iodesystems/std/testwait"

// Config is what Check and Scan look at.
type Config struct {
	// Root is the module's root directory, relative to the calling test's
	// package directory (go test runs a test there) or absolute.
	Root string
	// Allow is the allow file's path (relative like Root); "" is none.
	Allow string
	// Rules is the rules to apply; nil is All().
	Rules []Rule
	// WaitPkgs is the import paths of the wait packages (their Deadline,
	// Within): nil is TestwaitPkg alone. A repo moving off a copy of its
	// own lists both while both are imported.
	WaitPkgs []string
	// SkipDirs is directory names not walked, besides the defaults
	// (testdata, node_modules, vendor, tmp and any dot directory).
	SkipDirs []string
}

// Finding is one use: its rule, the file from Root (with slashes), its
// line, and the enclosing top-level function ("" at file level).
type Finding struct {
	Rule Rule
	File string
	Func string
	Line int
}

// Key is the finding as an allow-file entry matches it: "rule file func".
func (f Finding) Key() string { return string(f.Rule) + " " + f.File + " " + f.Func }

// Message is the finding as Check reports it: file:line (func): what and
// what to do instead.
func (f Finding) Message() string {
	return fmt.Sprintf("%s:%d (%s): %s", f.File, f.Line, f.Func, f.Rule.Message())
}

// Message is what the rule forbids and what to do instead.
func (r Rule) Message() string {
	switch r {
	case Sleep:
		return "time.Sleep in a test: wait for the event instead (a channel, testwait, an injected clock)"
	case GoTool:
		return "a test runs the go tool: run the test binary again as the program it needs (by its name, or an env switch); tests need no prebuilt fixtures"
	case Timer:
		return "a wall-clock deadline in a test: wait with testwait (After, Ctx, Deadline, Recv: the test's own deadline), or say why it is not a failure deadline in a `// testlint:timer <reason>` comment on the line"
	case Within:
		return "a failing testwait.Within is a deadline of its own: use testwait.Eventually(t, ok) (the test's deadline)"
	}
	return "rule " + string(r)
}

// Check scans c.Root and fails t (Errorf, one per finding) for each
// finding the allow file does not list, and for each allow entry that
// matches nothing.
func Check(t testing.TB, c Config) {
	t.Helper()
	root, err := filepath.Abs(c.Root)
	if err != nil {
		t.Fatal(err)
	}
	allow := map[string]string{}
	if c.Allow != "" {
		f, err := os.Open(c.Allow)
		if err != nil {
			t.Fatal(err)
		}
		var bad []string
		allow, bad = ReadAllow(f, c.Allow)
		f.Close()
		for _, b := range bad {
			t.Error(b)
		}
	}
	found, err := Scan(root, c)
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	for _, f := range found {
		if _, ok := allow[f.Key()]; ok {
			used[f.Key()] = true
			continue
		}
		t.Errorf("%s", f.Message())
	}
	var stale []string
	for k := range allow {
		if !used[k] {
			stale = append(stale, k)
		}
	}
	sort.Strings(stale)
	for _, k := range stale {
		t.Errorf("%s: %q matches nothing now: remove it", c.Allow, k)
	}
}

// Scan parses every _test.go under root (not under a skipped directory),
// in walk order, and returns c's rules' findings. c.Root is not used:
// root is the directory to walk.
func Scan(root string, c Config) ([]Finding, error) {
	skip := map[string]bool{"testdata": true, "node_modules": true, "tmp": true, "vendor": true}
	for _, d := range c.SkipDirs {
		skip[d] = true
	}
	var out []Finding
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			n := d.Name()
			if path != root && (strings.HasPrefix(n, ".") || skip[n]) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			return err
		}
		out = append(out, Inspect(fset, file, filepath.ToSlash(rel), c)...)
		return nil
	})
	return out, err
}

// Inspect returns c's rules' findings in one parsed file (parsed with
// parser.ParseComments, so testlint:timer comments are seen), naming it
// rel.
func Inspect(fset *token.FileSet, file *ast.File, rel string, c Config) []Finding {
	on := map[Rule]bool{}
	rules := c.Rules
	if rules == nil {
		rules = All()
	}
	for _, r := range rules {
		on[r] = true
	}
	waitPkgs := c.WaitPkgs
	if waitPkgs == nil {
		waitPkgs = []string{TestwaitPkg}
	}
	isWait := map[string]bool{}
	for _, p := range waitPkgs {
		isWait[p] = true
	}
	timeName, execName, ctxName := "", "", ""
	twNames := map[string]bool{}
	for _, im := range file.Imports {
		p, _ := strconv.Unquote(im.Path.Value)
		name := ""
		if im.Name != nil {
			name = im.Name.Name
		}
		switch {
		case p == "time":
			timeName = or(name, "time")
		case p == "os/exec":
			execName = or(name, "exec")
		case p == "context":
			ctxName = or(name, "context")
		case isWait[p]:
			twNames[or(name, p[strings.LastIndex(p, "/")+1:])] = true
		}
	}
	// the lines that say why their timer is not a failure deadline
	timerOK := map[int]bool{}
	for _, cg := range file.Comments {
		for _, cm := range cg.List {
			if _, why, ok := strings.Cut(cm.Text, "testlint:timer"); ok && strings.TrimSpace(why) != "" {
				timerOK[fset.Position(cm.Pos()).Line] = true
			}
		}
	}
	var out []Finding
	add := func(r Rule, fn string, pos token.Pos) {
		if on[r] {
			out = append(out, Finding{r, rel, fn, fset.Position(pos).Line})
		}
	}
	for _, decl := range file.Decls {
		fn := ""
		if fd, ok := decl.(*ast.FuncDecl); ok {
			fn = fd.Name.Name
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			if is, ok := n.(*ast.IfStmt); ok && len(twNames) > 0 && failingWithin(is, twNames) {
				add(Within, fn, is.Pos())
			}
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch sel.Sel.Name {
			case "SetDeadline", "SetReadDeadline", "SetWriteDeadline":
				if len(call.Args) == 1 && timeName != "" && fromNow(call.Args[0], timeName) && !timerOK[fset.Position(call.Pos()).Line] {
					add(Timer, fn, call.Pos())
				}
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			var rule Rule
			switch {
			case timeName != "" && pkg.Name == timeName && sel.Sel.Name == "Sleep":
				rule = Sleep
			case execName != "" && pkg.Name == execName && sel.Sel.Name == "Command":
				if len(call.Args) > 0 && isGo(call.Args[0]) {
					rule = GoTool
				}
			case execName != "" && pkg.Name == execName && sel.Sel.Name == "CommandContext":
				if len(call.Args) > 1 && isGo(call.Args[1]) {
					rule = GoTool
				}
			case timeName != "" && pkg.Name == timeName && sel.Sel.Name == "After",
				ctxName != "" && pkg.Name == ctxName && sel.Sel.Name == "WithTimeout":
				rule = Timer
			case ctxName != "" && pkg.Name == ctxName && sel.Sel.Name == "WithDeadline":
				if len(call.Args) == 2 && !isPkgCall(call.Args[1], twNames, "Deadline") {
					rule = Timer
				}
			}
			if rule == Timer && timerOK[fset.Position(call.Pos()).Line] {
				rule = ""
			}
			if rule != "" {
				add(rule, fn, call.Pos())
			}
			return true
		})
	}
	return out
}

// ReadAllow reads "rule file [func]  # why" lines from r (named name in
// its complaints), keyed as Finding.Key. A line without a why is refused,
// one complaint each: an entry is a reviewed exception, and the why is the
// review.
func ReadAllow(r io.Reader, name string) (allow map[string]string, bad []string) {
	allow = map[string]string{}
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		entry, why, ok := strings.Cut(line, "#")
		fields := strings.Fields(entry)
		if !ok || strings.TrimSpace(why) == "" || len(fields) < 2 || len(fields) > 3 {
			bad = append(bad, fmt.Sprintf("%s:%d: want `rule file [func]  # why`, got %q", name, n, line))
			continue
		}
		for len(fields) < 3 {
			fields = append(fields, "")
		}
		allow[strings.Join(fields, " ")] = strings.TrimSpace(why)
	}
	if err := sc.Err(); err != nil {
		bad = append(bad, fmt.Sprintf("%s: %v", name, err))
	}
	return allow, bad
}

// failingWithin: if !testwait.Within(...) { ... t.Fatal/Error ... }.
func failingWithin(is *ast.IfStmt, twNames map[string]bool) bool {
	u, ok := is.Cond.(*ast.UnaryExpr)
	if !ok || u.Op != token.NOT || !isPkgCall(u.X, twNames, "Within") {
		return false
	}
	fails := false
	ast.Inspect(is.Body, func(n ast.Node) bool {
		if _, ok := n.(*ast.FuncLit); ok {
			return false
		}
		if c, ok := n.(*ast.CallExpr); ok {
			if sel, ok := c.Fun.(*ast.SelectorExpr); ok {
				switch sel.Sel.Name {
				case "Fatal", "Fatalf", "Error", "Errorf", "FailNow":
					fails = true
				}
			}
		}
		return !fails
	})
	return fails
}

// isPkgCall: a call pkg.name(...), pkg one of pkgs.
func isPkgCall(e ast.Expr, pkgs map[string]bool, name string) bool {
	c, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := c.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && pkgs[id.Name]
}

// fromNow: time.Now().Add(...).
func fromNow(e ast.Expr, timeName string) bool {
	c, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := c.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Add" && isPkgCall(sel.X, map[string]bool{timeName: true}, "Now")
}

// isGo: the literal "go", or a literal path ending in /go.
func isGo(e ast.Expr) bool {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return false
	}
	s, _ := strconv.Unquote(lit.Value)
	return s == "go" || strings.HasSuffix(s, "/go")
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
