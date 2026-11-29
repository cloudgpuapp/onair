// Command onair shows which sensors, sharing services and listening ports are active on this Mac.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/phspagiari/onair/internal/collect"
	"github.com/phspagiari/onair/internal/format"
	"github.com/phspagiari/onair/internal/network"
	"github.com/phspagiari/onair/internal/procs"
	"github.com/phspagiari/onair/internal/runner"
	"github.com/phspagiari/onair/internal/status"
	"github.com/phspagiari/onair/internal/tui"
)

const usage = `Usage:
  onair [--backfill <duration>]                          live full-screen view
  onair status [--json] [--tls] [--backfill <duration>]  print one snapshot and exit
  onair --version | version                              print the version and exit

Flags:
  --backfill <duration>  how far back to read the sensor log
                         (default 12h for the live view, 1h for status)
  --json                 status only: print the snapshot as JSON
  --tls                  status only: connect to four public hosts and report whether
                         the certificate chain each presents comes from a CA in the
                         System keychain. The only network connection onair makes;
                         without it nothing connects anywhere.
`

// usageHint follows the usage text on bad usage only; -h prints the usage alone.
const usageHint = "\nRun 'onair -h' to show this help.\n"

// version is the release version. Release builds override it:
//
//	go build -ldflags "-X main.version=v1.2.3"
//
// When it is still "dev", the version Go recorded for the main module is used, so
// `go install github.com/phspagiari/onair@v0.1.0` reports its tag.
var version = "dev"

// pickVersion chooses the version to print: the stamped one, unless it is "dev" and
// the build recorded a real module version ("(devel)" and "" are not one).
func pickVersion(stamped, module string) string {
	if stamped == "dev" && module != "" && module != "(devel)" {
		return module
	}
	return stamped
}

// buildVersion is the version `onair --version` prints.
func buildVersion() string {
	module := ""
	if info, ok := debug.ReadBuildInfo(); ok {
		module = info.Main.Version
	}
	return pickVersion(version, module)
}

const (
	defaultBackfill     = time.Hour      // onair status
	defaultViewBackfill = 12 * time.Hour // onair

	exitInterrupted = 130 // 128 + SIGINT
	exitHangup      = 129 // 128 + SIGHUP
)

// env carries everything run needs from the outside world, so tests can inject it.
type env struct {
	runner runner.Runner
	now    func() time.Time
	host   string
	root   bool
	home   string // the user's home directory; "" disables browser site attribution
	// readFile and readDir read the browsers' permission files and the managed-preferences directory.
	readFile func(string) ([]byte, error)
	readDir  func(string) ([]os.DirEntry, error)
	// chain dials one host for `status --tls`; it is never called without that flag.
	chain network.ChainFunc
	// tui launches the live view; tests replace it so no real program starts.
	tui func(ctx context.Context, r runner.Runner, res *procs.Resolver, opt tui.Options) error
}

func main() {
	host, err := os.Hostname()
	if err != nil {
		host = "unknown"
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	e := env{
		runner: runner.Exec{}, now: time.Now, host: host, root: os.Geteuid() == 0,
		home: home, readFile: os.ReadFile, readDir: os.ReadDir,
		chain: network.DialChain,
		tui:   tui.Run,
	}
	os.Exit(run(os.Args[1:], runtime.GOOS, e, os.Stdout, os.Stderr))
}

// errText is an error's text made safe for a terminal. Errors quote what onair did not
// write: a command's output, a flag the user typed, the text of a failed write. The
// newline is kept out too, so the error stays on its own line.
func errText(err error) string { return format.Clean(err.Error()) }

// run dispatches on args and returns the process exit code.
func run(args []string, goos string, e env, stdout, stderr io.Writer) int {
	// The version needs no macOS, so it is answered before the platform guard.
	if len(args) > 0 && (args[0] == "--version" || args[0] == "version") {
		fmt.Fprintf(stdout, "onair %s\n", buildVersion())
		return 0
	}
	if goos != "darwin" {
		fmt.Fprintln(stderr, "onair: macOS only")
		return 1
	}
	if len(args) == 0 || (strings.HasPrefix(args[0], "-") && args[0] != "-h" && args[0] != "--help") {
		return runView(args, e, stdout, stderr)
	}
	switch args[0] {
	case "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	case "status":
		return runStatus(args[1:], e, stdout, stderr)
	default:
		fmt.Fprint(stderr, usage+usageHint)
		return 2
	}
}

// runView opens the live full-screen view.
func runView(args []string, e env, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("onair", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	backfill := fs.Duration("backfill", defaultViewBackfill, "how far back to read the sensor log")
	if code, done := parseFlags(fs, args, backfill, stdout, stderr); done {
		return code
	}
	err := e.tui(context.Background(), e.runner, procs.NewResolver(), tui.Options{
		Backfill: *backfill,
		Now:      e.now,
		Host:     e.host,
		Root:     e.root,
		Home:     e.home,
		ReadFile: e.readFile,
		ReadDir:  e.readDir,
		Chain:    e.chain, // reached only by the t key in the Network view
	})
	switch {
	case errors.Is(err, tea.ErrInterrupted): // an external SIGINT: a quiet exit, as a shell expects
		return exitInterrupted
	case errors.Is(err, tea.ErrProgramKilled): // tui.Run's context is cancelled only by SIGHUP: the terminal closed
		return exitHangup
	case err != nil:
		fmt.Fprintf(stderr, "onair: %s\n", errText(err))
		return 1
	}
	return 0
}

// parseFlags parses args and applies the checks both commands share. When done is
// true the command must stop and return code (help, or bad usage).
func parseFlags(fs *flag.FlagSet, args []string, backfill *time.Duration, stdout, stderr io.Writer) (code int, done bool) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, usage)
			return 0, true
		}
		fmt.Fprintf(stderr, "onair: %s\n%s", errText(err), usage+usageHint)
		return 2, true
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "onair: unexpected argument %q\n%s", fs.Arg(0), usage+usageHint)
		return 2, true
	}
	if *backfill <= 0 {
		fmt.Fprintf(stderr, "onair: --backfill must be positive, got %v\n%s", *backfill, usage+usageHint)
		return 2, true
	}
	return 0, false
}

func runStatus(args []string, e env, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "print the snapshot as JSON")
	tls := fs.Bool("tls", false, "check which CA signs the chains of four public hosts")
	backfill := fs.Duration("backfill", defaultBackfill, "how far back to read the sensor log")
	if code, done := parseFlags(fs, args, backfill, stdout, stderr); done {
		return code
	}

	snap := collect.Snapshot(context.Background(), e.runner, procs.NewResolver(), collect.Options{
		Backfill: *backfill,
		Now:      e.now,
		Host:     e.host,
		Root:     e.root,
		Home:     e.home,
		ReadFile: e.readFile,
		ReadDir:  e.readDir,
		TLS:      *tls,
		Chain:    e.chain,
	})
	var err error
	if *asJSON {
		err = status.JSON(stdout, snap)
	} else {
		err = status.Text(stdout, snap, snap.TakenAt)
	}
	if err != nil {
		fmt.Fprintf(stderr, "onair: write status: %s\n", errText(err))
		return 1
	}
	return 0
}
