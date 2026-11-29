// Package procs maps a bundle id back to the PIDs running it. macOS attributes a
// sensor to an app's bundle id, not to a process, so the tool lists processes with
// ps, finds each executable's enclosing bundle and reads its Info.plist.
package procs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"howett.net/plist"

	"github.com/phspagiari/onair/internal/runner"
)

const PSPath = "/bin/ps"

const timeout = 5 * time.Second

type Proc struct {
	PID int
	Exe string
}

// ParsePS parses `ps -axo pid=,comm=` output. Each line is optional spaces, a pid,
// one space and the executable path, which may itself contain spaces. Lines that do
// not fit are skipped.
func ParsePS(out []byte) []Proc {
	procs := []Proc{}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(strings.TrimRight(line, "\r"))
		pidStr, exe, ok := strings.Cut(line, " ")
		if !ok || exe == "" {
			continue
		}
		pid, err := strconv.Atoi(pidStr)
		if err != nil {
			continue
		}
		procs = append(procs, Proc{PID: pid, Exe: exe})
	}
	return procs
}

// List runs ps and parses it.
func List(ctx context.Context, r runner.Runner) ([]Proc, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := r.Run(ctx, PSPath, "-axo", "pid=,comm=")
	if err != nil {
		return nil, fmt.Errorf("ps: %w", err)
	}
	if res.ExitCode != 0 {
		return nil, fmt.Errorf("ps: exit status %d", res.ExitCode)
	}
	return ParsePS(res.Stdout), nil
}

// Resolver resolves executables to bundle ids, caching per bundle directory
// (including failures) so each Info.plist is read at most once.
type Resolver struct {
	ReadFile func(path string) ([]byte, error)

	mu    sync.Mutex
	cache map[string]string
}

func NewResolver() *Resolver {
	return &Resolver{ReadFile: os.ReadFile, cache: map[string]string{}}
}

var bundleSuffixes = []string{".app", ".appex", ".systemextension", ".xpc"}

func isBundleDir(name string) bool {
	for _, s := range bundleSuffixes {
		if strings.HasSuffix(name, s) {
			return true
		}
	}
	return false
}

// BundleID returns the CFBundleIdentifier of the bundle that exe is the main
// executable of. The rule:
//   - the nearest ancestor directory ending in .app, .appex, .systemextension or
//     .xpc decides; outer bundles are never consulted;
//   - exe must sit directly in <bundle>/Contents/MacOS, otherwise (helper tools such
//     as chrome_crashpad_handler under Frameworks) the result is "" and no plist is
//     read;
//   - an unreadable Info.plist or one without CFBundleIdentifier gives "".
//
// A Chrome helper must never resolve to com.google.Chrome, or the tool would suggest
// killing the wrong process.
func (r *Resolver) BundleID(exe string) string {
	dir, ok := bundleDir(exe)
	if !ok || filepath.Dir(exe) != filepath.Join(dir, "Contents", "MacOS") {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if id, hit := r.cache[dir]; hit {
		return id
	}
	id := r.readID(dir)
	r.cache[dir] = id
	return id
}

func bundleDir(exe string) (string, bool) {
	for dir := filepath.Dir(exe); ; {
		if isBundleDir(filepath.Base(dir)) {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

func (r *Resolver) readID(dir string) string {
	data, err := r.ReadFile(filepath.Join(dir, "Contents", "Info.plist"))
	if err != nil {
		return ""
	}
	var info struct {
		ID string `plist:"CFBundleIdentifier"`
	}
	if _, err := plist.Unmarshal(data, &info); err != nil {
		return ""
	}
	return info.ID
}

// Resolve maps each requested bundle id to the ascending PIDs running it. Every
// requested id is a key; an id with no process maps to an empty, non-nil slice.
func (r *Resolver) Resolve(procs []Proc, bundleIDs []string) map[string][]int {
	out := make(map[string][]int, len(bundleIDs))
	for _, id := range bundleIDs {
		out[id] = []int{}
	}
	for _, p := range procs {
		id := r.BundleID(p.Exe)
		if _, wanted := out[id]; wanted && id != "" {
			out[id] = append(out[id], p.PID)
		}
	}
	for _, pids := range out {
		sort.Ints(pids)
	}
	return out
}
