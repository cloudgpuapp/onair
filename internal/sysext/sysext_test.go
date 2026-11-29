package sysext

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/phspagiari/onair/internal/model"
	"github.com/phspagiari/onair/internal/runner"
)

func readFixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/list.txt")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestFixtureHasRealTabs(t *testing.T) {
	b := readFixture(t)
	if !strings.Contains(string(b), "\n\t\tBBBBBBBBBB\t") {
		t.Fatal("fixture lost its tabs: the row with empty enabled/active must start with two tabs")
	}
}

func TestParseSample(t *testing.T) {
	got := Parse(readFixture(t))
	want := []model.SystemExtension{
		{
			Category: "network_extension", TeamID: "AAAAAAAAAA", BundleID: "com.example.vpn.nwextension",
			Version: "3.2.1/3210", Name: "example-vpn", State: "activated enabled", Enabled: true, Active: true,
		},
		{
			Category: "endpoint_security", TeamID: "BBBBBBBBBB", BundleID: "com.example.edr.agent",
			Version: "4.21/118.20", Name: "Example Shield", State: "terminated waiting to uninstall on reboot",
		},
		{
			Category: "endpoint_security", TeamID: "BBBBBBBBBB", BundleID: "com.example.edr.agent",
			Version: "4.22/120.55", Name: "Example Shield", State: "activated enabled", Enabled: true, Active: true,
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Parse =\n%+v\nwant\n%+v", got, want)
	}
}

// A parser that split on whitespace instead of tabs would shift every field of the
// row whose enabled and active columns are empty, and would cut names and states
// that contain spaces.
func TestParseSplitsOnTabsNotSpaces(t *testing.T) {
	in := "1 extension(s)\n" +
		"--- com.apple.system_extension.cmio (Go to 'System Settings' to modify these system extension(s))\n" +
		"enabled\tactive\tteamID\tbundleID (version)\tname\t[state]\n" +
		"\t\tCCCCCCCCCC\tcom.example.cam.ext (1.0/1)\tExample Camera Extension\t[waiting for user approval]\n"
	got := Parse([]byte(in))
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1: %+v", len(got), got)
	}
	e := got[0]
	if e.Enabled || e.Active {
		t.Errorf("enabled/active = %v/%v, want false/false", e.Enabled, e.Active)
	}
	if e.TeamID != "CCCCCCCCCC" || e.BundleID != "com.example.cam.ext" || e.Version != "1.0/1" ||
		e.Name != "Example Camera Extension" || e.State != "waiting for user approval" || e.Category != "cmio" {
		t.Errorf("row = %+v", e)
	}
}

func TestParseEdgeCases(t *testing.T) {
	const header = "--- com.apple.system_extension.cmio (hint)\nenabled\tactive\tteamID\tbundleID (version)\tname\t[state]\n"
	cases := []struct {
		name string
		in   string
		want []model.SystemExtension
	}{
		{"zero extensions", "0 extension(s)\n", []model.SystemExtension{}},
		{"empty output", "", []model.SystemExtension{}},
		{
			"short row skipped",
			"2 extension(s)\n" + header +
				"*\t*\tAAAAAAAAAA\tcom.example.a (1/1)\n" +
				"*\t*\tDDDDDDDDDD\tcom.example.d (2.0/2)\tkept\t[activated enabled]\n",
			[]model.SystemExtension{{
				Category: "cmio", TeamID: "DDDDDDDDDD", BundleID: "com.example.d", Version: "2.0/2",
				Name: "kept", State: "activated enabled", Enabled: true, Active: true,
			}},
		},
		{
			"row before any category header is skipped",
			"1 extension(s)\n*\t*\tAAAAAAAAAA\tcom.example.a (1/1)\tx\t[activated enabled]\n",
			[]model.SystemExtension{},
		},
		{
			"version is the last parenthesised group",
			"1 extension(s)\n" + header +
				"*\t*\tEEEEEEEEEE\tcom.example.e (beta) (3.1/9)\te\t[activated enabled]\n",
			[]model.SystemExtension{{
				Category: "cmio", TeamID: "EEEEEEEEEE", BundleID: "com.example.e (beta)", Version: "3.1/9",
				Name: "e", State: "activated enabled", Enabled: true, Active: true,
			}},
		},
		{
			"no version in parentheses",
			"1 extension(s)\n" + header +
				"*\t*\tFFFFFFFFFF\tcom.example.f\tf\t[activated enabled]\n",
			[]model.SystemExtension{{
				Category: "cmio", TeamID: "FFFFFFFFFF", BundleID: "com.example.f", Version: "",
				Name: "f", State: "activated enabled", Enabled: true, Active: true,
			}},
		},
		{
			"CRLF line endings",
			"1 extension(s)\r\n" + header +
				"*\t*\tGGGGGGGGGG\tcom.example.g (1/1)\tg\t[activated enabled]\r\n",
			[]model.SystemExtension{{
				Category: "cmio", TeamID: "GGGGGGGGGG", BundleID: "com.example.g", Version: "1/1",
				Name: "g", State: "activated enabled", Enabled: true, Active: true,
			}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Parse([]byte(c.in))
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("Parse =\n%+v\nwant\n%+v", got, c.want)
			}
		})
	}
}

const listKey = "/usr/bin/systemextensionsctl list"

func TestList(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name    string
		resp    runner.FakeResponse
		wantLen int
		wantErr string
	}{
		{"success", runner.FakeResponse{Stdout: readFixture(t)}, 3, ""},
		{"zero extensions is success", runner.FakeResponse{Stdout: []byte("0 extension(s)\n")}, 0, ""},
		{"non-zero exit", runner.FakeResponse{ExitCode: 1}, 0, "systemextensionsctl exit 1"},
		{"runner error", runner.FakeResponse{Err: boom}, 0, "boom"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &runner.Fake{Responses: map[string]runner.FakeResponse{listKey: c.resp}}
			got, err := List(context.Background(), f)
			if c.wantErr != "" {
				if err == nil || err.Error() != c.wantErr {
					t.Fatalf("err = %v, want %q", err, c.wantErr)
				}
				if got != nil {
					t.Errorf("got = %+v, want nil on error", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != c.wantLen {
				t.Errorf("len = %d, want %d", len(got), c.wantLen)
			}
		})
	}
}

// Output that does not match what the parser knows must be an error, never "no extensions".
func TestListRejectsDriftedOutput(t *testing.T) {
	const header = "--- com.apple.system_extension.cmio (hint)\nenabled\tactive\tteamID\tbundleID (version)\tname\t[state]\n"
	row := "*\t*\tAAAAAAAAAA\tcom.example.a (1/1)\ta\t[activated enabled]\n"
	cases := []struct {
		name    string
		out     string
		wantErr string
	}{
		{"empty output", "", "unrecognised systemextensionsctl output"},
		{"no count line", header + row, "unrecognised systemextensionsctl output"},
		{"count line not first", "\n1 extension(s)\n" + header + row, "unrecognised systemextensionsctl output"},
		{"reworded count line", "1 extensions found\n" + header + row, "unrecognised systemextensionsctl output"},
		{"count larger than parsed", "2 extension(s)\n" + header + row, "systemextensionsctl reported 2 extension(s), parsed 1"},
		{"rows with a drifted format", "1 extension(s)\n" + header + "*\t*\tAAAAAAAAAA\tcom.example.a (1/1)\n", "systemextensionsctl reported 1 extension(s), parsed 0"},
		{"count smaller than parsed", "0 extension(s)\n" + header + row, "systemextensionsctl reported 0 extension(s), parsed 1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &runner.Fake{Responses: map[string]runner.FakeResponse{listKey: {Stdout: []byte(c.out)}}}
			got, err := List(context.Background(), f)
			if err == nil || err.Error() != c.wantErr {
				t.Fatalf("err = %v, want %q", err, c.wantErr)
			}
			if got != nil {
				t.Errorf("got = %+v, want nil on error", got)
			}
		})
	}
}

func TestListAcceptsCRLFCountLine(t *testing.T) {
	in := "1 extension(s)\r\n--- com.apple.system_extension.cmio (hint)\r\n*\t*\tAAAAAAAAAA\tcom.example.a (1/1)\ta\t[activated enabled]\r\n"
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{listKey: {Stdout: []byte(in)}}}
	got, err := List(context.Background(), f)
	if err != nil || len(got) != 1 {
		t.Fatalf("got %+v, err %v", got, err)
	}
}

func TestPathIsAbsolute(t *testing.T) {
	if Path != "/usr/bin/systemextensionsctl" {
		t.Errorf("Path = %q", Path)
	}
}
