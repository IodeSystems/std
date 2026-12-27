package testlint

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// This module's own tests keep the rules.
func TestThisModule(t *testing.T) {
	Check(t, Config{Root: ".."})
}

func write(t *testing.T, dir, name, src string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

func keys(fs []Finding) string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Key())
	}
	return strings.Join(out, "|")
}

const both = `package x

import (
	"os/exec"
	tm "time"
)

type fake struct{}

func (fake) Sleep(int) {}

func helper() {
	tm.Sleep(1)
	exec.Command("go", "build", ".").Run()
	exec.Command("git", "status").Run()
	var f fake
	f.Sleep(1)
}

var _ = func() { exec.CommandContext(nil, "/usr/local/go/bin/go", "env") }
`

// The checker finds a sleep and the go tool, through an import alias too,
// and leaves other commands, other Sleeps, non-test files and skipped
// directories alone.
func TestScanFindsSleepAndGoTool(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a_test.go", "a.go", "testdata/b_test.go", ".git/c_test.go", "gen/d_test.go"} {
		write(t, dir, name, both)
	}
	got, err := Scan(dir, Config{SkipDirs: []string{"gen"}})
	if err != nil {
		t.Fatal(err)
	}
	want := "sleep a_test.go helper|gotool a_test.go helper|gotool a_test.go "
	if keys(got) != want {
		t.Fatalf("found %q, want %q", keys(got), want)
	}
	got, err = Scan(dir, Config{Rules: []Rule{GoTool}, SkipDirs: []string{"gen"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := "gotool a_test.go helper|gotool a_test.go "; keys(got) != want {
		t.Fatalf("Rules {gotool}: found %q, want %q", keys(got), want)
	}
}

const timers = `package x

import (
	ctxpkg "context"
	"net"
	"testing"
	tm "time"

	"%s"
)

func waits(t *testing.T, c net.Conn, ch chan int) {
	select {
	case <-ch:
	case <-tm.After(5 * tm.Second):
		t.Fatal("no value")
	}
	select {
	case <-ch:
		t.Fatal("a value")
	case <-tm.After(100 * tm.Millisecond): // testlint:timer a window: nothing comes within it
	}
	ctx, cancel := ctxpkg.WithTimeout(ctxpkg.Background(), tm.Second)
	defer cancel()
	_, c2 := ctxpkg.WithDeadline(ctx, tm.Now().Add(tm.Second))
	defer c2()
	_, c3 := ctxpkg.WithDeadline(ctx, testwait.Deadline(t))
	defer c3()
	_ = c.SetReadDeadline(tm.Now().Add(5 * tm.Second))
	_ = c.SetReadDeadline(testwait.Deadline(t))
	_ = tm.After(tm.Second) // testlint:timer
}

func helper(t *testing.T, ok func() bool) {
	if !testwait.Within(10*tm.Second, ok) {
		t.Fatalf("not yet")
	}
	if testwait.Within(tm.Second, ok) {
		t.Fatalf("too soon")
	}
	if !testwait.Within(tm.Second, ok) {
		return
	}
}
`

// The timer rule finds time.After, context.WithTimeout/WithDeadline and a
// conn deadline from now, through aliases, and passes a line that says why
// and a deadline at testwait.Deadline; the within rule finds a failing
// Within and passes a Within whose false is an answer. A wait package of
// a repo's own is known by WaitPkgs.
func TestScanFindsTimers(t *testing.T) {
	// line 33: a testlint:timer comment with no reason is no reason.
	want := "timer:15 timer:23 timer:25 timer:29 timer:31 within:35"
	// with a wait package the config does not name, its Deadline is a
	// timer and its Within unknown.
	notKnown := "timer:15 timer:23 timer:25 timer:27 timer:29 timer:31"
	for _, tc := range []struct {
		imp      string
		waitPkgs []string
		want     string
	}{
		{TestwaitPkg, nil, want},
		{"example.com/m/internal/testwait", nil, notKnown},
		{"example.com/m/internal/testwait", []string{"example.com/m/internal/testwait", TestwaitPkg}, want},
	} {
		dir := t.TempDir()
		write(t, dir, "w_test.go", fmt.Sprintf(timers, tc.imp))
		got, err := Scan(dir, Config{WaitPkgs: tc.waitPkgs})
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		for _, f := range got {
			lines = append(lines, string(f.Rule)+":"+strconv.Itoa(f.Line))
		}
		if strings.Join(lines, " ") != tc.want {
			t.Errorf("%s %q: found %q, want %q", tc.imp, tc.waitPkgs, lines, tc.want)
		}
	}
}

// fakeTB records what Check reports.
type fakeTB struct {
	testing.TB
	errs []string
}

func (f *fakeTB) Helper()                   {}
func (f *fakeTB) Error(args ...any)         { f.errs = append(f.errs, fmt.Sprint(args...)) }
func (f *fakeTB) Errorf(s string, a ...any) { f.errs = append(f.errs, fmt.Sprintf(s, a...)) }
func (f *fakeTB) Fatal(args ...any)         { panic(fmt.Sprint(args...)) }

// Check reports each finding the allow file does not list with file:line
// and the rule's message, each allow entry that matches nothing, and each
// allow line without a why.
func TestCheck(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "pkg/a_test.go", both)
	allow := filepath.Join(dir, "allow.txt")
	write(t, dir, "allow.txt", `# reviewed exceptions
sleep pkg/a_test.go helper  # the delay is what is measured
gotool pkg/a_test.go  # file level: a test of the go tool itself
sleep pkg/gone_test.go helper  # was fixed
timer pkg/a_test.go helper
`)
	f := &fakeTB{}
	Check(f, Config{Root: dir, Allow: allow})
	want := []string{
		allow + ":5: want `rule file [func]  # why`, got \"timer pkg/a_test.go helper\"",
		"pkg/a_test.go:14 (helper): " + GoTool.Message(),
		allow + `: "sleep pkg/gone_test.go helper" matches nothing now: remove it`,
	}
	if strings.Join(f.errs, "\n") != strings.Join(want, "\n") {
		t.Fatalf("reported:\n%s\nwant:\n%s", strings.Join(f.errs, "\n"), strings.Join(want, "\n"))
	}

	f = &fakeTB{}
	Check(f, Config{Root: dir, Rules: []Rule{Timer, Within}})
	if len(f.errs) != 0 {
		t.Fatalf("Rules {timer, within}, no allow file: reported %q", f.errs)
	}
}
