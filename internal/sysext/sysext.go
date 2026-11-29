// Package sysext lists the macOS system extensions from `systemextensionsctl list`.
package sysext

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/phspagiari/onair/internal/model"
	"github.com/phspagiari/onair/internal/runner"
)

const (
	Path = "/usr/bin/systemextensionsctl"

	listTimeout = 5 * time.Second

	categoryPrefix = "--- com.apple.system_extension."
	rowFields      = 6
)

// Parse reads the output of `systemextensionsctl list`. Rows are TAB-separated
// and the first two fields (enabled, active) can be empty, so the line is split
// on "\t" and never trimmed or split on spaces. A row with fewer than six fields,
// or one outside any category section, is skipped.
func Parse(out []byte) []model.SystemExtension {
	exts := []model.SystemExtension{}
	category := ""
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if rest, ok := strings.CutPrefix(line, categoryPrefix); ok {
			category, _, _ = strings.Cut(rest, " ")
			continue
		}
		if category == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) < rowFields || f[0] == "enabled" {
			continue
		}
		bundle, version := splitBundle(f[3])
		exts = append(exts, model.SystemExtension{
			Category: category,
			TeamID:   f[2],
			BundleID: bundle,
			Version:  version,
			Name:     f[4],
			State:    strings.TrimSuffix(strings.TrimPrefix(f[5], "["), "]"),
			Enabled:  f[0] == "*",
			Active:   f[1] == "*",
		})
	}
	return exts
}

// splitBundle splits "bundleID (version)" at the last parenthesised group.
func splitBundle(s string) (bundle, version string) {
	i := strings.LastIndex(s, " (")
	if i < 0 || !strings.HasSuffix(s, ")") {
		return s, ""
	}
	return s[:i], s[i+2 : len(s)-1]
}

// countLine is the first line of valid output: "<N> extension(s)".
var countLine = regexp.MustCompile(`^(\d+) extension\(s\)$`)

// declaredCount reads N from the first line of out.
func declaredCount(out []byte) (int, bool) {
	first, _, _ := strings.Cut(string(out), "\n")
	m := countLine.FindStringSubmatch(strings.TrimSuffix(first, "\r"))
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	return n, err == nil
}

// List runs `systemextensionsctl list`. A non-zero exit is an error. Output whose
// first line is not "<N> extension(s)", or whose row count differs from N, is an
// error too: a format change must not read as "no extensions".
func List(ctx context.Context, r runner.Runner) ([]model.SystemExtension, error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	res, err := r.Run(ctx, Path, "list")
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 {
		return nil, fmt.Errorf("systemextensionsctl exit %d", res.ExitCode)
	}
	want, ok := declaredCount(res.Stdout)
	if !ok {
		return nil, errors.New("unrecognised systemextensionsctl output")
	}
	exts := Parse(res.Stdout)
	if len(exts) != want {
		return nil, fmt.Errorf("systemextensionsctl reported %d extension(s), parsed %d", want, len(exts))
	}
	return exts, nil
}
