// Package browser attributes a camera or microphone hold to the site that last used it.
//
// macOS reports that "Google Chrome" holds the camera, not which site. Chromium
// browsers record, per site and per profile, when a media permission was last used;
// this package reads that record. The answer is an inference: see Attribute.
package browser

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/phspagiari/onair/internal/model"
	"github.com/phspagiari/onair/internal/runner"
)

// Family is a Chromium-based browser, by bundle id.
type Family struct {
	BundleID string
	DataDir  string // relative to <home>/Library/Application Support
}

// Families are the browsers whose permission records Attribute understands.
var Families = []Family{
	{"com.google.Chrome", "Google/Chrome"},
	{"com.microsoft.edgemac", "Microsoft Edge"},
	{"com.brave.Browser", "BraveSoftware/Brave-Browser"},
	{"company.thebrowser.Browser", "Arc/User Data"},
	{"org.chromium.Chromium", "Chromium"},
}

// FamilyFor returns the family with the given bundle id.
func FamilyFor(bundleID string) (Family, bool) {
	for _, f := range Families {
		if f.BundleID == bundleID {
			return f, true
		}
	}
	return Family{}, false
}

// Instance is one running browser process and the user data directory it uses.
type Instance struct {
	PID     int
	DataDir string // absolute
}

const (
	psPath          = "/bin/ps"
	psTimeout       = 5 * time.Second
	userDataDirFlag = "--user-data-dir="
)

// Instances runs `ps` for pids and returns one Instance per PID that is listed. A PID
// that has exited is absent, not an error. DataDir is the value of --user-data-dir=
// when present (it may contain spaces and is not quoted: it ends at the next " --" or
// at the end of the line), otherwise the family's default directory under home.
func Instances(ctx context.Context, r runner.Runner, fam Family, pids []int, home string) ([]Instance, error) {
	if len(pids) == 0 {
		return nil, nil
	}
	parts := make([]string, len(pids))
	for i, p := range pids {
		parts[i] = strconv.Itoa(p)
	}
	ctx, cancel := context.WithTimeout(ctx, psTimeout)
	defer cancel()
	// The exit code is not relied on: whatever ps listed is used, and a PID it did not
	// list is simply absent.
	res, err := r.Run(ctx, psPath, "-o", "pid=,command=", "-p", strings.Join(parts, ","))
	if err != nil {
		return nil, err
	}
	def := filepath.Join(home, "Library", "Application Support", filepath.FromSlash(fam.DataDir))
	var out []Instance
	for _, line := range strings.Split(string(res.Stdout), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		pidText, command, _ := strings.Cut(line, " ")
		pid, err := strconv.Atoi(pidText)
		if err != nil {
			continue
		}
		out = append(out, Instance{PID: pid, DataDir: userDataDir(command, def)})
	}
	return out, nil
}

func userDataDir(command, def string) string {
	i := strings.Index(command, userDataDirFlag)
	if i < 0 {
		return def
	}
	val := command[i+len(userDataDirFlag):]
	if end := strings.Index(val, " --"); end >= 0 {
		val = val[:end]
	}
	val = strings.TrimSpace(val)
	if val == "" {
		return def
	}
	return val
}

// Capture-service markers: a Chromium browser captures the camera in a utility child of
// its main process running the video capture service, and the microphone in one running
// the audio service.
const (
	videoCaptureService = "--utility-sub-type=video_capture.mojom.VideoCaptureService"
	audioService        = "--utility-sub-type=audio.mojom.AudioService"
)

// CaptureCandidates returns the subset of pids (ascending) that have a live capture-service
// child for kind: for the camera a direct child whose command contains the video capture
// service marker, for the microphone the audio service marker. Other kinds return nil, nil.
//
// This is elimination, not detection. The helper can linger after capture ends, so its
// presence does not prove the instance is capturing; an instance without it cannot be.
// Only a runner error is an error; the exit code is not relied on.
func CaptureCandidates(ctx context.Context, r runner.Runner, kind model.Kind, pids []int) ([]int, error) {
	var marker string
	switch kind {
	case model.KindCamera:
		marker = videoCaptureService
	case model.KindMic:
		marker = audioService
	default:
		return nil, nil
	}
	if len(pids) == 0 {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, psTimeout)
	defer cancel()
	res, err := r.Run(ctx, psPath, "-axo", "pid=,ppid=,command=")
	if err != nil {
		return nil, err
	}
	wanted := make(map[int]bool, len(pids))
	for _, p := range pids {
		wanted[p] = true
	}
	found := map[int]bool{}
	for _, line := range strings.Split(string(res.Stdout), "\n") {
		_, rest, ok := strings.Cut(strings.TrimSpace(line), " ") // drop the child's own pid
		if !ok {
			continue
		}
		ppidText, command, ok := strings.Cut(strings.TrimSpace(rest), " ")
		if !ok {
			continue
		}
		ppid, err := strconv.Atoi(ppidText)
		if err != nil || !wanted[ppid] || !strings.Contains(command, marker) {
			continue
		}
		found[ppid] = true
	}
	if len(found) == 0 {
		return nil, nil
	}
	out := make([]int, 0, len(found))
	for p := range found {
		out = append(out, p)
	}
	sort.Ints(out)
	return out, nil
}

// ReadFile reads a file; Attribute takes it as a parameter so tests need no disk.
type ReadFile func(path string) ([]byte, error)

const (
	// likelyWindow is how far before the hold's start a last_used may fall and still
	// count as "this hold": the permission is stamped when the stream opens, which can
	// precede the log line that sets Since.
	likelyWindow = 2 * time.Minute

	// chromeEpochOffset is the seconds between 1601-01-01 and 1970-01-01 UTC.
	chromeEpochOffset = 11644473600

	defaultProfile = "Default"
)

// Real Preferences files hold about a hundred exception categories whose entries do not
// share a shape (a "setting" that is an object, a category that is a bare boolean, ...).
// So nothing is decoded into a typed value until the one category we need is reached:
// the document is walked with json.RawMessage, and every entry is decoded on its own.

// field returns the value of an object member, or nil when raw is not an object or has
// no such member.
func field(raw json.RawMessage, name string) json.RawMessage {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return nil
	}
	return obj[name]
}

// members returns the members of a JSON object, or nil when raw is not one.
func members(raw json.RawMessage) map[string]json.RawMessage {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return nil
	}
	return obj
}

// lastUsed returns an allowed entry's last_used: the entry's "setting" must be the
// number 1 and "last_used" a decimal number written as a string or as a JSON number.
func lastUsed(entry json.RawMessage) (time.Time, bool) {
	var setting float64
	if json.Unmarshal(field(entry, "setting"), &setting) != nil || setting != 1 {
		return time.Time{}, false
	}
	raw := field(entry, "last_used")
	var text string
	if json.Unmarshal(raw, &text) != nil {
		var n json.Number
		if json.Unmarshal(raw, &n) != nil {
			return time.Time{}, false
		}
		text = n.String()
	}
	return parseChromeMicros(text)
}

type profileRef struct{ dir, name string }

// Attribute names the site that most recently used the sensor. It returns nil when kind
// is not camera or microphone, when no instance has an allowed origin with a last_used,
// or when nothing can be read; it never returns an error, unreadable files are skipped.
//
// The result is an inference. Chromium records when a site last used a permission, not
// which tab holds the stream now. An entry is "in the window" when the hold's start is
// known and the site used the permission no earlier than two minutes before it.
// Confidence is ConfLikely only when exactly one instance (by PID) has an in-window
// entry, because the PID is what lets a caller suggest killing one process: when several
// instances qualify, the newest entry is still returned but as ConfLastUsed, so no
// process is singled out. Several profiles of one instance count as one instance.
func Attribute(kind model.Kind, instances []Instance, since time.Time, sinceKnown bool, read ReadFile) *model.Via {
	var section string
	switch kind {
	case model.KindCamera:
		section = "media_stream_camera"
	case model.KindMic:
		section = "media_stream_mic"
	default:
		return nil
	}

	var best *model.Via
	inWindow := map[int]bool{} // PIDs of instances with an allowed entry in the window
	for _, inst := range instances {
		for _, p := range profiles(inst, read) {
			raw, err := read(filepath.Join(inst.DataDir, p.dir, "Preferences"))
			if err != nil {
				continue
			}
			exceptions := field(field(field(raw, "profile"), "content_settings"), "exceptions")
			for key, entry := range members(field(exceptions, section)) {
				used, ok := lastUsed(entry)
				if !ok {
					continue
				}
				if sinceKnown && !used.Before(since.Add(-likelyWindow)) {
					inWindow[inst.PID] = true
				}
				if best != nil && !used.After(best.LastUsed) {
					continue
				}
				best = &model.Via{
					Origin:   origin(key),
					Profile:  p.name,
					PID:      inst.PID,
					LastUsed: used,
				}
			}
		}
	}
	if best == nil {
		return nil
	}
	// Exactly one instance in the window: the newest entry is in the window too (it is at
	// least as new as any in-window entry), so it belongs to that instance.
	best.Confidence = model.ConfLastUsed
	if len(inWindow) == 1 && inWindow[best.PID] {
		best.Confidence = model.ConfLikely
	}
	return best
}

// profiles lists the profile directories of an instance, sorted so ties are stable. When
// Local State cannot be read, or names no profile, it is the single directory Default.
func profiles(inst Instance, read ReadFile) []profileRef {
	fallback := []profileRef{{defaultProfile, defaultProfile}}
	raw, err := read(filepath.Join(inst.DataDir, "Local State"))
	if err != nil {
		return fallback
	}
	cache := members(field(field(raw, "profile"), "info_cache"))
	if len(cache) == 0 {
		return fallback
	}
	out := make([]profileRef, 0, len(cache))
	for dir, info := range cache {
		var name string
		_ = json.Unmarshal(field(info, "name"), &name) // not a string: shown by its directory
		if name == "" {
			name = dir
		}
		out = append(out, profileRef{dir, name})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].dir < out[j].dir })
	return out
}

// parseChromeMicros converts microseconds since 1601-01-01 UTC to a time.
func parseChromeMicros(s string) (time.Time, bool) {
	us, err := strconv.ParseInt(s, 10, 64)
	if err != nil || us <= 0 {
		return time.Time{}, false
	}
	return time.UnixMicro(us - chromeEpochOffset*1_000_000).UTC(), true
}

// origin is the content-settings key up to its first comma, without the default port.
func origin(key string) string {
	o, _, _ := strings.Cut(key, ",")
	switch {
	case strings.HasPrefix(o, "https://"):
		o = strings.TrimSuffix(o, ":443")
	case strings.HasPrefix(o, "http://"):
		o = strings.TrimSuffix(o, ":80")
	}
	return o
}
