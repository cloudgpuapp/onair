package procs

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/phspagiari/onair/internal/runner"
)

const (
	chromeExe  = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	helperExe  = "/Applications/Google Chrome.app/Contents/Frameworks/Google Chrome Framework.framework/Versions/100.0.1000.10/Helpers/Google Chrome Helper (Renderer).app/Contents/MacOS/Google Chrome Helper (Renderer)"
	helperDir  = "/Applications/Google Chrome.app/Contents/Frameworks/Google Chrome Framework.framework/Versions/100.0.1000.10/Helpers/Google Chrome Helper (Renderer).app"
	chromeDir  = "/Applications/Google Chrome.app"
	extExe     = "/Library/SystemExtensions/00000000-0000-4000-8000-000000000001/com.example.camera-extension.systemextension/Contents/MacOS/com.example.camera-extension"
	extDir     = "/Library/SystemExtensions/00000000-0000-4000-8000-000000000001/com.example.camera-extension.systemextension"
	cfprefsdEx = "/usr/sbin/cfprefsd"
)

func xmlPlist(id string) []byte {
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>` + id + `</string></dict></plist>`)
}

func plistFiles() map[string][]byte {
	return map[string][]byte{
		chromeDir + "/Contents/Info.plist": xmlPlist("com.google.Chrome"),
		helperDir + "/Contents/Info.plist": xmlPlist("com.google.Chrome.helper.renderer"),
		extDir + "/Contents/Info.plist":    xmlPlist("com.example.camera-extension"),
	}
}

func newResolver(files map[string][]byte, reads *[]string) *Resolver {
	r := NewResolver()
	r.ReadFile = func(path string) ([]byte, error) {
		if reads != nil {
			*reads = append(*reads, path)
		}
		b, ok := files[path]
		if !ok {
			return nil, os.ErrNotExist
		}
		return b, nil
	}
	return r
}

func TestBundleID(t *testing.T) {
	// The helper's plist is missing: the nearest bundle still decides, so the answer
	// is "" and never the outer com.google.Chrome.
	missingHelper := plistFiles()
	delete(missingHelper, helperDir+"/Contents/Info.plist")

	tests := []struct {
		name  string
		files map[string][]byte
		exe   string
		want  string
	}{
		{"app", plistFiles(), chromeExe, "com.google.Chrome"},
		{"helper uses its own plist", plistFiles(), helperExe, "com.google.Chrome.helper.renderer"},
		{"helper with unreadable plist never resolves to outer app", missingHelper, helperExe, ""},
		{"system extension", plistFiles(), extExe, "com.example.camera-extension"},
		{"no bundle ancestor", plistFiles(), cfprefsdEx, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := newResolver(tt.files, nil).BundleID(tt.exe); got != tt.want {
				t.Errorf("BundleID(%q) = %q, want %q", tt.exe, got, tt.want)
			}
		})
	}
}

func TestBundleIDUnreadableHelperDoesNotReadOuterBundle(t *testing.T) {
	files := plistFiles()
	delete(files, helperDir+"/Contents/Info.plist")
	var reads []string
	newResolver(files, &reads).BundleID(helperExe)
	if want := []string{helperDir + "/Contents/Info.plist"}; !reflect.DeepEqual(reads, want) {
		t.Errorf("reads = %v, want only %v", reads, want)
	}
}

func TestBundleIDNonMainExecutableReadsNothing(t *testing.T) {
	exe := chromeDir + "/Contents/Frameworks/Google Chrome Framework.framework/Versions/100.0.1000.10/Helpers/chrome_crashpad_handler"
	var reads []string
	if got := newResolver(plistFiles(), &reads).BundleID(exe); got != "" {
		t.Errorf("BundleID = %q, want empty", got)
	}
	if len(reads) != 0 {
		t.Errorf("ReadFile called for non-main executable: %v", reads)
	}
}

func TestBundleIDNoIdentifier(t *testing.T) {
	files := map[string][]byte{
		chromeDir + "/Contents/Info.plist": []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>CFBundleName</key><string>x</string></dict></plist>`),
	}
	if got := newResolver(files, nil).BundleID(chromeExe); got != "" {
		t.Errorf("BundleID = %q, want empty", got)
	}
}

func TestBundleIDGarbagePlist(t *testing.T) {
	files := map[string][]byte{chromeDir + "/Contents/Info.plist": []byte("not a plist")}
	if got := newResolver(files, nil).BundleID(chromeExe); got != "" {
		t.Errorf("BundleID = %q, want empty", got)
	}
}

func TestBundleIDCachesPerBundleDir(t *testing.T) {
	var reads []string
	r := newResolver(plistFiles(), &reads)
	a := r.BundleID(chromeExe)
	b := r.BundleID(chromeDir + "/Contents/MacOS/Other")
	if a != "com.google.Chrome" || b != "com.google.Chrome" {
		t.Fatalf("got %q and %q", a, b)
	}
	if len(reads) != 1 {
		t.Errorf("ReadFile called %d times, want 1: %v", len(reads), reads)
	}
}

func TestBundleIDCachesNegativeResults(t *testing.T) {
	var reads []string
	r := newResolver(map[string][]byte{}, &reads)
	r.BundleID(chromeExe)
	r.BundleID(chromeExe)
	if len(reads) != 1 {
		t.Errorf("ReadFile called %d times, want 1: %v", len(reads), reads)
	}
}

func TestBundleIDBinaryPlist(t *testing.T) {
	data, err := os.ReadFile("testdata/Info.binary.plist")
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 6 || string(data[:6]) != "bplist" {
		t.Fatalf("fixture is not a binary plist")
	}
	files := map[string][]byte{"/Applications/Binary.app/Contents/Info.plist": data}
	got := newResolver(files, nil).BundleID("/Applications/Binary.app/Contents/MacOS/Binary")
	if got != "com.example.Binary" {
		t.Errorf("BundleID = %q, want com.example.Binary", got)
	}
}

func TestParsePS(t *testing.T) {
	data, err := os.ReadFile("testdata/ps.txt")
	if err != nil {
		t.Fatal(err)
	}
	procs := ParsePS(data)
	if len(procs) != 40 {
		t.Fatalf("len = %d, want 40", len(procs))
	}
	has := func(p Proc) bool {
		for _, q := range procs {
			if q == p {
				return true
			}
		}
		return false
	}
	for _, want := range []Proc{
		{105, chromeExe},
		{1240, "/System/Library/CoreServices/ControlCenter.app/Contents/MacOS/ControlCenter"},
	} {
		if !has(want) {
			t.Errorf("missing %+v", want)
		}
	}
}

func TestParsePSSkipsMalformed(t *testing.T) {
	got := ParsePS([]byte("  12 /bin/a b\n\nnotapid /bin/x\n 7\n  9 /bin/c\n"))
	want := []Proc{{12, "/bin/a b"}, {9, "/bin/c"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParsePS = %+v, want %+v", got, want)
	}
}

func TestResolve(t *testing.T) {
	data, err := os.ReadFile("testdata/ps.txt")
	if err != nil {
		t.Fatal(err)
	}
	// Helper plists are unreadable here, so helpers resolve to "" and never to Chrome.
	files := plistFiles()
	delete(files, helperDir+"/Contents/Info.plist")
	r := newResolver(files, nil)
	got := r.Resolve(ParsePS(data), []string{"com.google.Chrome", "com.example.camera-extension", "com.missing"})
	want := map[string][]int{
		"com.google.Chrome":            {105},
		"com.example.camera-extension": {24680},
		"com.missing":                  {},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Resolve = %v, want %v", got, want)
	}
	if got["com.missing"] == nil {
		t.Error("missing id must map to non-nil empty slice")
	}
}

func TestResolveSortsPIDs(t *testing.T) {
	r := newResolver(plistFiles(), nil)
	got := r.Resolve([]Proc{{30, chromeExe}, {10, chromeExe}, {20, chromeExe}}, []string{"com.google.Chrome"})
	if want := []int{10, 20, 30}; !reflect.DeepEqual(got["com.google.Chrome"], want) {
		t.Errorf("pids = %v, want %v", got["com.google.Chrome"], want)
	}
}

func TestList(t *testing.T) {
	key := runner.Key(PSPath, "-axo", "pid=,comm=")
	ok := []byte("  105 /Applications/Google Chrome.app/Contents/MacOS/Google Chrome\n")

	t.Run("success", func(t *testing.T) {
		f := &runner.Fake{Responses: map[string]runner.FakeResponse{key: {Stdout: ok}}}
		got, err := List(context.Background(), f)
		if err != nil {
			t.Fatal(err)
		}
		if want := []Proc{{105, chromeExe}}; !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})
	t.Run("non-zero exit", func(t *testing.T) {
		f := &runner.Fake{Responses: map[string]runner.FakeResponse{key: {Stdout: ok, ExitCode: 1}}}
		if _, err := List(context.Background(), f); err == nil {
			t.Error("want error on non-zero exit")
		}
	})
	t.Run("runner error", func(t *testing.T) {
		boom := errors.New("boom")
		f := &runner.Fake{Responses: map[string]runner.FakeResponse{key: {Err: boom}}}
		_, err := List(context.Background(), f)
		if !errors.Is(err, boom) {
			t.Errorf("err = %v, want wrapping boom", err)
		}
	})
}
