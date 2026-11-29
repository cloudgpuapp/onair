package management

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/phspagiari/onair/internal/model"
	"github.com/phspagiari/onair/internal/runner"
)

const (
	enrollmentKey = "/usr/bin/profiles status -type enrollment"
	profilesKey   = "/usr/sbin/system_profiler SPConfigurationProfileDataType -json"
)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseEnrollment(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want model.Enrollment
	}{
		{
			"enrolled and user approved",
			string(readFixture(t, "enrollment_enrolled.txt")),
			model.Enrollment{Known: true, Enrolled: true, UserApproved: true, Server: "mdm.example.com"},
		},
		{
			"enrolled without user approval",
			"Enrolled via DEP: No\nMDM enrollment: Yes\nMDM server: https://mdm.example.com/command\n",
			model.Enrollment{Known: true, Enrolled: true, Server: "mdm.example.com"},
		},
		{
			"not enrolled has no server line",
			"Enrolled via DEP: No\nMDM enrollment: No\n",
			model.Enrollment{Known: true},
		},
		{
			"DEP yes",
			"Enrolled via DEP: Yes\nMDM enrollment: Yes (User Approved)\nMDM server: https://mdm.example.com:8443/mdm/checkin\n",
			model.Enrollment{Known: true, Enrolled: true, UserApproved: true, DEP: true, Server: "mdm.example.com:8443"},
		},
		{
			"server without a scheme",
			"Enrolled via DEP: No\nMDM enrollment: Yes\nMDM server: mdm.example.com/command\n",
			model.Enrollment{Known: true, Enrolled: true, Server: "mdm.example.com"},
		},
		{
			"CRLF line endings",
			"Enrolled via DEP: No\r\nMDM enrollment: Yes (User Approved)\r\nMDM server: https://mdm.example.com/command\r\n",
			model.Enrollment{Known: true, Enrolled: true, UserApproved: true, Server: "mdm.example.com"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ParseEnrollment([]byte(c.in))
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestParseEnrollmentUnknown(t *testing.T) {
	cases := map[string]string{
		"garbage":                  "profiles: this is not what we expected\n",
		"empty":                    "",
		"DEP line only":            "Enrolled via DEP: Yes\n",
		"unrecognised enrollment":  "MDM enrollment: Maybe\n",
		"enrollment value missing": "MDM enrollment:\n",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			got := ParseEnrollment([]byte(in))
			if got.Known {
				t.Errorf("Known = true for %q: %+v", in, got)
			}
			if got.Err == "" {
				t.Errorf("Err is empty, want a reason: %+v", got)
			}
			if got.Enrolled || got.UserApproved || got.Server != "" {
				t.Errorf("an unknown reading must not carry state: %+v", got)
			}
		})
	}
}

func TestEnrollmentCommand(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name    string
		resp    runner.FakeResponse
		known   bool
		wantErr string
	}{
		{"success", runner.FakeResponse{Stdout: readFixture(t, "enrollment_enrolled.txt")}, true, ""},
		{"non-zero exit", runner.FakeResponse{ExitCode: 1}, false, "profiles exit 1"},
		{"runner error", runner.FakeResponse{Err: boom}, false, "boom"},
		{"garbage", runner.FakeResponse{Stdout: []byte("???")}, false, "no MDM enrollment line in profiles output"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &runner.Fake{Responses: map[string]runner.FakeResponse{enrollmentKey: c.resp}}
			got := Enrollment(context.Background(), f)
			if got.Known != c.known || got.Err != c.wantErr {
				t.Errorf("Known=%v Err=%q, want %v / %q", got.Known, got.Err, c.known, c.wantErr)
			}
		})
	}
}

func TestParseProfilesSample(t *testing.T) {
	got, err := ParseProfiles(readFixture(t, "profiles.json"))
	if err != nil {
		t.Fatal(err)
	}
	want := []model.Profile{{
		Name:              "Example VPN",
		Organization:      "Example Corp",
		Identifier:        "com.example.mdm.vpn",
		InstallDate:       "2026-02-03 04:05:06 +0000",
		RemovalDisallowed: true,
		PayloadTypes:      []string{"com.apple.security.pem", "com.apple.vpn.managed.applayer"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestParseProfiles(t *testing.T) {
	twoSections := `{"SPConfigurationProfileDataType":[
	  {"_name":"spconfigprofile_section_deviceconfigprofiles","_items":[
	    {"_name":"Zeta Wifi","spconfigprofile_profile_identifier":"com.example.zeta"}]},
	  {"_name":"spconfigprofile_section_userconfigprofiles","_items":[
	    {"_name":"Alpha Mail","spconfigprofile_profile_identifier":"com.example.alpha","spconfigprofile_organization":"Example Corp"}]}
	]}`
	dupPayloads := `{"SPConfigurationProfileDataType":[{"_items":[
	  {"_name":"P","spconfigprofile_profile_identifier":"com.example.p","_items":[
	    {"_name":"com.apple.b"},{"_name":"com.apple.a"},{"_name":"com.apple.b"},{"_name":"com.apple.a"}]}]}]}`
	noParens := `{"SPConfigurationProfileDataType":[{"_items":[
	  {"_name":"P","spconfigprofile_profile_identifier":"com.example.p","spconfigprofile_install_date":"2026-02-03"}]}]}`
	removalNo := `{"SPConfigurationProfileDataType":[{"_items":[
	  {"_name":"P","spconfigprofile_profile_identifier":"com.example.p","spconfigprofile_RemovalDisallowed":"no"}]}]}`

	t.Run("two sections are flattened and sorted by name", func(t *testing.T) {
		got, err := ParseProfiles([]byte(twoSections))
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || got[0].Name != "Alpha Mail" || got[1].Name != "Zeta Wifi" {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("organisation absent", func(t *testing.T) {
		got, err := ParseProfiles([]byte(twoSections))
		if err != nil {
			t.Fatal(err)
		}
		if got[1].Organization != "" || got[0].Organization != "Example Corp" {
			t.Errorf("organisations = %q, %q", got[0].Organization, got[1].Organization)
		}
	})
	t.Run("empty array is zero profiles and no error", func(t *testing.T) {
		got, err := ParseProfiles([]byte(`{"SPConfigurationProfileDataType":[]}`))
		if err != nil {
			t.Fatal(err)
		}
		if got == nil || len(got) != 0 {
			t.Errorf("got %#v, want an empty non-nil slice", got)
		}
	})
	t.Run("valid json without the expected key is an error, not no profiles", func(t *testing.T) {
		for _, doc := range []string{`{}`, `{"SPOther":[]}`, `{"SPConfigurationProfileDataType":null}`, `[]`, `null`} {
			got, err := ParseProfiles([]byte(doc))
			if err == nil {
				t.Errorf("%s: want an error, got %#v", doc, got)
			} else if doc != `[]` && !strings.Contains(err.Error(), "unrecognised system_profiler output") {
				t.Errorf("%s: err = %v", doc, err)
			}
		}
	})
	t.Run("invalid json is an error", func(t *testing.T) {
		if _, err := ParseProfiles([]byte("{not json")); err == nil {
			t.Error("want an error")
		}
	})
	t.Run("payload types sorted and unique", func(t *testing.T) {
		got, err := ParseProfiles([]byte(dupPayloads))
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"com.apple.a", "com.apple.b"}
		if !reflect.DeepEqual(got[0].PayloadTypes, want) {
			t.Errorf("PayloadTypes = %v, want %v", got[0].PayloadTypes, want)
		}
	})
	t.Run("profile without payloads has an empty non-nil list", func(t *testing.T) {
		got, err := ParseProfiles([]byte(twoSections))
		if err != nil {
			t.Fatal(err)
		}
		if got[0].PayloadTypes == nil || len(got[0].PayloadTypes) != 0 {
			t.Errorf("PayloadTypes = %#v", got[0].PayloadTypes)
		}
	})
	t.Run("install date without parentheses is kept as printed", func(t *testing.T) {
		got, err := ParseProfiles([]byte(noParens))
		if err != nil {
			t.Fatal(err)
		}
		if got[0].InstallDate != "2026-02-03" {
			t.Errorf("InstallDate = %q", got[0].InstallDate)
		}
	})
	t.Run("removal not disallowed", func(t *testing.T) {
		got, err := ParseProfiles([]byte(removalNo))
		if err != nil {
			t.Fatal(err)
		}
		if got[0].RemovalDisallowed {
			t.Error("RemovalDisallowed = true for \"no\"")
		}
	})
}

func TestProfilesCommand(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name    string
		resp    runner.FakeResponse
		wantLen int
		wantErr string
	}{
		{"success", runner.FakeResponse{Stdout: readFixture(t, "profiles.json")}, 1, ""},
		{"non-zero exit", runner.FakeResponse{ExitCode: 3}, 0, "system_profiler exit 3"},
		{"runner error", runner.FakeResponse{Err: boom}, 0, "boom"},
		{"invalid json", runner.FakeResponse{Stdout: []byte("{")}, 0, "parse"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &runner.Fake{Responses: map[string]runner.FakeResponse{profilesKey: c.resp}}
			got, err := Profiles(context.Background(), f)
			switch {
			case c.wantErr == "":
				if err != nil {
					t.Fatal(err)
				}
				if len(got) != c.wantLen {
					t.Errorf("len = %d, want %d", len(got), c.wantLen)
				}
			case c.wantErr == "parse":
				if err == nil {
					t.Error("want a parse error")
				}
			default:
				if err == nil || err.Error() != c.wantErr {
					t.Errorf("err = %v, want %q", err, c.wantErr)
				}
			}
		})
	}
}

type stubEntry struct {
	name string
	mode fs.FileMode
}

func (e stubEntry) Name() string               { return e.name }
func (e stubEntry) IsDir() bool                { return e.mode.IsDir() }
func (e stubEntry) Type() fs.FileMode          { return e.mode.Type() }
func (e stubEntry) Info() (fs.FileInfo, error) { return nil, errors.New("not needed") }

func readDirOf(entries ...os.DirEntry) func(string) ([]os.DirEntry, error) {
	return func(dir string) ([]os.DirEntry, error) {
		if dir != ManagedPrefsDir {
			return nil, errors.New("unexpected dir " + dir)
		}
		return entries, nil
	}
}

func TestManagedDomains(t *testing.T) {
	t.Run("plist files, sorted, suffix removed", func(t *testing.T) {
		got, err := ManagedDomains(readDirOf(
			stubEntry{name: "com.example.zeta.plist"},
			stubEntry{name: "com.example.alpha.plist"},
		))
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"com.example.alpha", "com.example.zeta"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
	t.Run("directory ignored", func(t *testing.T) {
		got, err := ManagedDomains(readDirOf(
			stubEntry{name: "com.example.a.plist"},
			stubEntry{name: "alice", mode: fs.ModeDir},
			stubEntry{name: "com.example.dir.plist", mode: fs.ModeDir},
		))
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"com.example.a"}; !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
	t.Run("non-plist ignored", func(t *testing.T) {
		got, err := ManagedDomains(readDirOf(
			stubEntry{name: "com.example.a.plist"},
			stubEntry{name: ".DS_Store"},
			stubEntry{name: "notes.txt"},
			stubEntry{name: "com.example.b.plist.bak"},
		))
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"com.example.a"}; !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
	t.Run("symlink is not a regular file", func(t *testing.T) {
		got, err := ManagedDomains(readDirOf(stubEntry{name: "com.example.link.plist", mode: fs.ModeSymlink}))
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 0 {
			t.Errorf("got %v", got)
		}
	})
	t.Run("empty directory is an empty non-nil list", func(t *testing.T) {
		got, err := ManagedDomains(readDirOf())
		if err != nil {
			t.Fatal(err)
		}
		if got == nil || len(got) != 0 {
			t.Errorf("got %#v", got)
		}
	})
	t.Run("missing directory is empty and not an error", func(t *testing.T) {
		got, err := ManagedDomains(func(string) ([]os.DirEntry, error) {
			return nil, &fs.PathError{Op: "open", Path: ManagedPrefsDir, Err: fs.ErrNotExist}
		})
		if err != nil {
			t.Fatalf("err = %v", err)
		}
		if got == nil || len(got) != 0 {
			t.Errorf("got %#v", got)
		}
	})
	t.Run("other error is returned", func(t *testing.T) {
		_, err := ManagedDomains(func(string) ([]os.DirEntry, error) {
			return nil, &fs.PathError{Op: "open", Path: ManagedPrefsDir, Err: fs.ErrPermission}
		})
		if !errors.Is(err, fs.ErrPermission) {
			t.Errorf("err = %v, want permission error", err)
		}
	})
}

func TestCollect(t *testing.T) {
	exts := []model.SystemExtension{
		{Category: "network_extension", BundleID: "com.example.vpn.nwextension"},
		{Category: "endpoint_security", BundleID: "com.example.edr.agent"},
		{Category: "cmio", BundleID: "com.example.cam.ext"},
	}
	goodDir := readDirOf(stubEntry{name: "com.example.a.plist"})
	badDir := func(string) ([]os.DirEntry, error) { return nil, errors.New("dir boom") }
	goodResp := map[string]runner.FakeResponse{
		enrollmentKey: {Stdout: readFixture(t, "enrollment_enrolled.txt")},
		profilesKey:   {Stdout: readFixture(t, "profiles.json")},
	}
	clone := func(over map[string]runner.FakeResponse) *runner.Fake {
		m := map[string]runner.FakeResponse{}
		for k, v := range goodResp {
			m[k] = v
		}
		for k, v := range over {
			m[k] = v
		}
		return &runner.Fake{Responses: m}
	}

	t.Run("all sources fine", func(t *testing.T) {
		m, profs, perr := Collect(context.Background(), clone(nil), goodDir, exts, nil)
		if perr != nil {
			t.Fatal(perr)
		}
		if !m.Enrollment.Known || !m.Enrollment.Enrolled || m.Enrollment.Server != "mdm.example.com" {
			t.Errorf("enrollment = %+v", m.Enrollment)
		}
		if len(m.Profiles) != 1 || len(profs) != 1 || profs[0].Name != "Example VPN" {
			t.Errorf("profiles = %+v / %+v", m.Profiles, profs)
		}
		if !reflect.DeepEqual(m.ManagedDomains, []string{"com.example.a"}) {
			t.Errorf("domains = %v", m.ManagedDomains)
		}
		if len(m.Extensions) != 2 || m.Extensions[0].Category != "endpoint_security" || m.Extensions[1].Category != "cmio" {
			t.Errorf("extensions = %+v (network_extension must be excluded)", m.Extensions)
		}
		if m.ProfilesErr != "" || m.ManagedDomainsErr != "" || m.ExtensionsErr != "" || m.Enrollment.Err != "" {
			t.Errorf("unexpected errors: %+v", m)
		}
	})

	t.Run("enrollment fails alone", func(t *testing.T) {
		f := clone(map[string]runner.FakeResponse{enrollmentKey: {ExitCode: 1}})
		m, _, perr := Collect(context.Background(), f, goodDir, exts, nil)
		if perr != nil {
			t.Fatal(perr)
		}
		if m.Enrollment.Known || m.Enrollment.Err != "profiles exit 1" {
			t.Errorf("enrollment = %+v", m.Enrollment)
		}
		if len(m.Profiles) != 1 || len(m.ManagedDomains) != 1 || len(m.Extensions) != 2 {
			t.Errorf("other sources lost: %+v", m)
		}
	})

	t.Run("profiles fail alone", func(t *testing.T) {
		f := clone(map[string]runner.FakeResponse{profilesKey: {ExitCode: 1}})
		m, profs, perr := Collect(context.Background(), f, goodDir, exts, nil)
		if perr == nil || perr.Error() != "system_profiler exit 1" {
			t.Errorf("profiles error = %v", perr)
		}
		if profs != nil {
			t.Errorf("profiles = %+v, want nil", profs)
		}
		if m.ProfilesErr != "system_profiler exit 1" {
			t.Errorf("ProfilesErr = %q", m.ProfilesErr)
		}
		if m.Profiles == nil || len(m.Profiles) != 0 {
			t.Errorf("Profiles = %#v, want empty non-nil", m.Profiles)
		}
		if !m.Enrollment.Known || len(m.ManagedDomains) != 1 || len(m.Extensions) != 2 {
			t.Errorf("other sources lost: %+v", m)
		}
	})

	t.Run("managed domains fail alone", func(t *testing.T) {
		m, _, perr := Collect(context.Background(), clone(nil), badDir, exts, nil)
		if perr != nil {
			t.Fatal(perr)
		}
		if m.ManagedDomainsErr != "dir boom" {
			t.Errorf("ManagedDomainsErr = %q", m.ManagedDomainsErr)
		}
		if m.ManagedDomains == nil || len(m.ManagedDomains) != 0 {
			t.Errorf("ManagedDomains = %#v, want empty non-nil", m.ManagedDomains)
		}
		if !m.Enrollment.Known || len(m.Profiles) != 1 || len(m.Extensions) != 2 {
			t.Errorf("other sources lost: %+v", m)
		}
	})

	t.Run("extensions fail alone", func(t *testing.T) {
		m, _, perr := Collect(context.Background(), clone(nil), goodDir, nil, errors.New("sysext boom"))
		if perr != nil {
			t.Fatal(perr)
		}
		if m.ExtensionsErr != "sysext boom" {
			t.Errorf("ExtensionsErr = %q", m.ExtensionsErr)
		}
		if m.Extensions == nil || len(m.Extensions) != 0 {
			t.Errorf("Extensions = %#v, want empty non-nil", m.Extensions)
		}
		if !m.Enrollment.Known || len(m.Profiles) != 1 || len(m.ManagedDomains) != 1 {
			t.Errorf("other sources lost: %+v", m)
		}
	})

	t.Run("every source failing", func(t *testing.T) {
		f := &runner.Fake{Responses: map[string]runner.FakeResponse{
			enrollmentKey: {Err: errors.New("e boom")},
			profilesKey:   {Err: errors.New("p boom")},
		}}
		m, _, perr := Collect(context.Background(), f, badDir, nil, errors.New("x boom"))
		if perr == nil || perr.Error() != "p boom" {
			t.Errorf("profiles error = %v", perr)
		}
		if m.Enrollment.Known || m.Enrollment.Err != "e boom" ||
			m.ProfilesErr != "p boom" || m.ManagedDomainsErr != "dir boom" || m.ExtensionsErr != "x boom" {
			t.Errorf("m = %+v", m)
		}
	})
}
