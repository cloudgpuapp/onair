// Package listeners lists listening TCP ports by parsing `lsof -F` output.
package listeners

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/phspagiari/onair/internal/model"
	"github.com/phspagiari/onair/internal/runner"
)

const LsofPath = "/usr/sbin/lsof"

const timeout = 5 * time.Second

// Args are the lsof arguments: no name resolution, TCP listeners only, field output.
func Args() []string {
	return []string{"+c", "0", "-nP", "-iTCP", "-sTCP:LISTEN", "-F", "pcLPtn"}
}

type key struct {
	pid   int
	port  int
	scope string
}

// Parse turns `lsof -F pcLPtn` output into listener rows. Only `n` lines create
// rows; `p`, `c` and `L` start a process block. Rows with the same
// (PID, Port, Scope) merge, keeping the first Bind seen.
func Parse(out []byte) []model.Listener {
	var (
		pid     int
		pidOK   bool
		command string
		user    string
		seen    = map[key]bool{}
		rows    = []model.Listener{}
	)
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		val := line[1:]
		switch line[0] {
		case 'p':
			n, err := strconv.Atoi(val)
			pid, pidOK = n, err == nil
			command, user = "", ""
		case 'c':
			command = val
		case 'L':
			user = val
		case 'n':
			if !pidOK {
				continue
			}
			bind, port, ok := splitAddr(val)
			if !ok {
				continue
			}
			scope := scopeOf(bind)
			k := key{pid, port, scope}
			if seen[k] {
				continue
			}
			seen[k] = true
			rows = append(rows, model.Listener{Port: port, Bind: bind, Scope: scope, Command: command, PID: pid, User: user})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if ra, rb := scopeRank(a.Scope), scopeRank(b.Scope); ra != rb {
			return ra < rb
		}
		if a.Port != b.Port {
			return a.Port < b.Port
		}
		return a.PID < b.PID
	})
	return rows
}

// splitAddr splits "host:port" at the last colon. ok is false when the port is not numeric.
func splitAddr(s string) (bind string, port int, ok bool) {
	i := strings.LastIndex(s, ":")
	if i < 0 {
		return "", 0, false
	}
	port, err := strconv.Atoi(s[i+1:])
	if err != nil || port < 0 {
		return "", 0, false
	}
	return s[:i], port, true
}

func scopeOf(bind string) string {
	switch {
	case bind == "*":
		return "all"
	case bind == "[::1]", strings.HasPrefix(bind, "127."):
		return "loopback"
	}
	return "address"
}

func scopeRank(scope string) int {
	switch scope {
	case "all":
		return 0
	case "address":
		return 1
	}
	return 2
}

// Collect runs lsof and parses it. Exit 1 with empty stdout means no listeners.
func Collect(ctx context.Context, r runner.Runner) ([]model.Listener, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := r.Run(ctx, LsofPath, Args()...)
	if err != nil {
		return nil, fmt.Errorf("lsof: %w", err)
	}
	switch {
	case res.ExitCode == 0:
		return Parse(res.Stdout), nil
	case res.ExitCode == 1 && len(res.Stdout) == 0:
		return []model.Listener{}, nil
	}
	return nil, fmt.Errorf("lsof: exit status %d", res.ExitCode)
}
