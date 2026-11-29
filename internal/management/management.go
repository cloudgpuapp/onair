// Package management reports the MDM state of the Mac: enrollment, installed
// configuration profiles and managed preference domains. A source that cannot be
// read carries its error; nothing here guesses a state.
package management

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/phspagiari/onair/internal/model"
	"github.com/phspagiari/onair/internal/runner"
)

const (
	ProfilesPath    = "/usr/bin/profiles"
	ProfilerPath    = "/usr/sbin/system_profiler"
	ManagedPrefsDir = "/Library/Managed Preferences"

	enrollmentTimeout = 5 * time.Second
	profilesTimeout   = 20 * time.Second

	networkExtension = "network_extension"
)

// ParseEnrollment reads `profiles status -type enrollment`. Known is true only when
// the "MDM enrollment:" line is present and says Yes or No; anything else is an
// unknown reading with Err set and no other field filled.
func ParseEnrollment(out []byte) model.Enrollment {
	var (
		enrollment, server string
		haveEnrollment     bool
		dep                bool
	)
	for _, line := range strings.Split(string(out), "\n") {
		key, val, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		switch strings.TrimSpace(key) {
		case "MDM enrollment":
			enrollment, haveEnrollment = val, true
		case "Enrolled via DEP":
			dep = strings.HasPrefix(val, "Yes")
		case "MDM server":
			server = val
		}
	}
	if !haveEnrollment {
		return model.Enrollment{Err: "no MDM enrollment line in profiles output"}
	}
	e := model.Enrollment{Known: true, DEP: dep, Server: serverHost(server)}
	switch {
	case strings.HasPrefix(enrollment, "Yes"):
		e.Enrolled = true
		e.UserApproved = strings.Contains(enrollment, "(User Approved)")
	case strings.HasPrefix(enrollment, "No"):
	default:
		return model.Enrollment{Err: fmt.Sprintf("unrecognised MDM enrollment value %q", enrollment)}
	}
	return e
}

// serverHost is the host of the MDM server URL, with no scheme or path.
func serverHost(raw string) string {
	if raw == "" {
		return ""
	}
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	if u, err := url.Parse("//" + raw); err == nil {
		return u.Host
	}
	return ""
}

// Enrollment runs `profiles status -type enrollment`.
func Enrollment(ctx context.Context, r runner.Runner) model.Enrollment {
	ctx, cancel := context.WithTimeout(ctx, enrollmentTimeout)
	defer cancel()
	res, err := r.Run(ctx, ProfilesPath, "status", "-type", "enrollment")
	if err != nil {
		return model.Enrollment{Err: err.Error()}
	}
	if res.ExitCode != 0 {
		return model.Enrollment{Err: fmt.Sprintf("profiles exit %d", res.ExitCode)}
	}
	return ParseEnrollment(res.Stdout)
}

// profilerKey is the top-level key of `system_profiler SPConfigurationProfileDataType -json`.
const profilerKey = "SPConfigurationProfileDataType"

type profilerDoc struct {
	Sections []struct {
		Items []struct {
			Name              string `json:"_name"`
			Organization      string `json:"spconfigprofile_organization"`
			Identifier        string `json:"spconfigprofile_profile_identifier"`
			RemovalDisallowed string `json:"spconfigprofile_RemovalDisallowed"`
			InstallDate       string `json:"spconfigprofile_install_date"`
			Payloads          []struct {
				Name string `json:"_name"`
			} `json:"_items"`
		} `json:"_items"`
	} `json:"SPConfigurationProfileDataType"`
}

// ParseProfiles reads `system_profiler SPConfigurationProfileDataType -json`,
// flattening the device and user sections. Profiles are sorted by name; each
// profile's payload types are sorted and unique.
func ParseProfiles(out []byte) ([]model.Profile, error) {
	// Valid JSON that lacks the expected key is not "no profiles": a macOS update that
	// renames it would otherwise read as an unmanaged Mac.
	var top map[string]json.RawMessage
	if err := json.Unmarshal(out, &top); err != nil {
		return nil, fmt.Errorf("parse system_profiler output: %w", err)
	}
	raw, ok := top[profilerKey]
	if !ok || string(raw) == "null" {
		return nil, errors.New("unrecognised system_profiler output")
	}
	var doc profilerDoc
	if err := json.Unmarshal(out, &doc); err != nil {
		return nil, fmt.Errorf("parse system_profiler output: %w", err)
	}
	profiles := []model.Profile{}
	for _, sec := range doc.Sections {
		for _, it := range sec.Items {
			seen := map[string]bool{}
			types := []string{}
			for _, p := range it.Payloads {
				if p.Name != "" && !seen[p.Name] {
					seen[p.Name] = true
					types = append(types, p.Name)
				}
			}
			sort.Strings(types)
			profiles = append(profiles, model.Profile{
				Name:              it.Name,
				Organization:      it.Organization,
				Identifier:        it.Identifier,
				InstallDate:       installDate(it.InstallDate),
				RemovalDisallowed: strings.EqualFold(it.RemovalDisallowed, "yes"),
				PayloadTypes:      types,
			})
		}
	}
	sort.SliceStable(profiles, func(i, j int) bool {
		if profiles[i].Name != profiles[j].Name {
			return profiles[i].Name < profiles[j].Name
		}
		return profiles[i].Identifier < profiles[j].Identifier
	})
	return profiles, nil
}

// installDate is the text inside the last parentheses of the printed date
// ("Tuesday, … (2026-02-03 04:05:06 +0000)"); a date without parentheses is kept
// as printed.
func installDate(s string) string {
	if !strings.HasSuffix(s, ")") {
		return s
	}
	i := strings.LastIndex(s, "(")
	if i < 0 {
		return s
	}
	return s[i+1 : len(s)-1]
}

// Profiles runs `system_profiler SPConfigurationProfileDataType -json`.
func Profiles(ctx context.Context, r runner.Runner) ([]model.Profile, error) {
	ctx, cancel := context.WithTimeout(ctx, profilesTimeout)
	defer cancel()
	res, err := r.Run(ctx, ProfilerPath, "SPConfigurationProfileDataType", "-json")
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 {
		return nil, fmt.Errorf("system_profiler exit %d", res.ExitCode)
	}
	return ParseProfiles(res.Stdout)
}

// ManagedDomains lists the preference domains that have a managed plist in
// ManagedPrefsDir: regular files ending ".plist", suffix removed, sorted. Per-user
// directories are ignored. A missing directory is an empty list, not an error.
func ManagedDomains(readDir func(string) ([]os.DirEntry, error)) ([]string, error) {
	entries, err := readDir(ManagedPrefsDir)
	if errors.Is(err, fs.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	domains := []string{}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		if d, ok := strings.CutSuffix(e.Name(), ".plist"); ok && d != "" {
			domains = append(domains, d)
		}
	}
	sort.Strings(domains)
	return domains, nil
}

// Collect gathers every management source independently; it never fails as a whole.
// exts and extsErr come from sysext.List, which the caller runs once. The second
// and third results repeat the profiles and their error, so the network package can
// derive managed payloads without a second system_profiler run.
func Collect(ctx context.Context, r runner.Runner, readDir func(string) ([]os.DirEntry, error), exts []model.SystemExtension, extsErr error) (model.Management, []model.Profile, error) {
	m := model.Management{
		Enrollment: Enrollment(ctx, r),
		Profiles:   []model.Profile{},
	}

	profiles, profErr := Profiles(ctx, r)
	if profErr != nil {
		m.ProfilesErr = profErr.Error()
	} else {
		m.Profiles = profiles
	}

	domains, domErr := ManagedDomains(readDir)
	if domErr != nil {
		m.ManagedDomainsErr = domErr.Error()
		domains = []string{}
	}
	m.ManagedDomains = domains

	m.Extensions = []model.SystemExtension{}
	if extsErr != nil {
		m.ExtensionsErr = extsErr.Error()
	} else {
		for _, e := range exts {
			if e.Category != networkExtension {
				m.Extensions = append(m.Extensions, e)
			}
		}
	}
	return m, profiles, profErr
}
