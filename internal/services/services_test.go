package services

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/phspagiari/onair/internal/model"
	"github.com/phspagiari/onair/internal/runner"
)

var launchctlTargets = []struct {
	id, label, target, hint string
}{
	{"remote_login", "Remote Login", "system/com.openssh.sshd", "System Settings → General → Sharing → Remote Login"},
	{"screen_sharing", "Screen Sharing", "system/com.apple.screensharing", "System Settings → General → Sharing → Screen Sharing"},
	{"file_sharing", "File Sharing", "system/com.apple.smbd", "System Settings → General → Sharing → File Sharing"},
	{"remote_apple_events", "Remote Apple Events", "system/com.apple.AEServer", "System Settings → General → Sharing → Remote Application Scripting"},
}

const btKey = "/usr/sbin/system_profiler SPBluetoothDataType -json"

func launchctlKey(target string) string {
	return runner.Key(LaunchctlPath, "print", target)
}

// fakeAll answers every launchctl target with the same response.
func fakeAll(resp runner.FakeResponse) *runner.Fake {
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{}}
	for _, t := range launchctlTargets {
		f.Responses[launchctlKey(t.target)] = resp
	}
	return f
}

func TestLaunchctlOutcomes(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name    string
		resp    runner.FakeResponse
		state   model.Tri
		wantErr string
	}{
		{"exit 0 is on", runner.FakeResponse{ExitCode: 0}, model.On, ""},
		{"exit 113 is off", runner.FakeResponse{ExitCode: 113}, model.Off, ""},
		{"other exit is unknown", runner.FakeResponse{ExitCode: 1}, model.Unknown, "launchctl exit 1"},
		{"runner error is unknown", runner.FakeResponse{Err: boom}, model.Unknown, "boom"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Launchctl(context.Background(), fakeAll(c.resp))
			if len(got) != 4 {
				t.Fatalf("len = %d, want 4", len(got))
			}
			for i, s := range got {
				if s.State != c.state {
					t.Errorf("%s state = %q, want %q", s.ID, s.State, c.state)
				}
				if s.Err != c.wantErr {
					t.Errorf("%s err = %q, want %q", s.ID, s.Err, c.wantErr)
				}
				if s.Inferred {
					t.Errorf("%s Inferred = true, want false", s.ID)
				}
				want := launchctlTargets[i]
				if s.ID != want.id || s.Label != want.label || s.Hint != want.hint {
					t.Errorf("row %d = %+v, want %s/%s/%s", i, s, want.id, want.label, want.hint)
				}
			}
		})
	}
}

func TestLaunchctlMixedStates(t *testing.T) {
	f := &runner.Fake{Responses: map[string]runner.FakeResponse{
		launchctlKey("system/com.openssh.sshd"):        {ExitCode: 0},
		launchctlKey("system/com.apple.screensharing"): {ExitCode: 113},
		launchctlKey("system/com.apple.smbd"):          {ExitCode: 2},
		launchctlKey("system/com.apple.AEServer"):      {Err: errors.New("no launchctl")},
	}}
	got := Launchctl(context.Background(), f)
	want := []model.Tri{model.On, model.Off, model.Unknown, model.Unknown}
	for i, s := range got {
		if s.State != want[i] {
			t.Errorf("%s state = %q, want %q", s.ID, s.State, want[i])
		}
	}
	if got[2].Err != "launchctl exit 2" || got[3].Err != "no launchctl" {
		t.Errorf("errs = %q, %q", got[2].Err, got[3].Err)
	}
}

func btFake(stdout string, exit int, err error) *runner.Fake {
	return &runner.Fake{Responses: map[string]runner.FakeResponse{
		btKey: {Stdout: []byte(stdout), ExitCode: exit, Err: err},
	}}
}

func readFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestBluetooth(t *testing.T) {
	discoverable := `{"SPBluetoothDataType":[{"controller_properties":{"controller_state":"attrib_on","controller_discoverable":"attrib_on"}}]}`
	cases := []struct {
		name       string
		fake       *runner.Fake
		state      model.Tri
		detail     string
		errNonZero bool
		wantErr    string
	}{
		{"fixture on", btFake(readFixture(t, "bluetooth_on.json"), 0, nil), model.On, "", false, ""},
		{"fixture off", btFake(readFixture(t, "bluetooth_off.json"), 0, nil), model.Off, "", false, ""},
		{"discoverable", btFake(discoverable, 0, nil), model.On, "discoverable", false, ""},
		{"invalid json", btFake("{not json", 0, nil), model.Unknown, "", true, ""},
		{"empty array", btFake(`{"SPBluetoothDataType":[]}`, 0, nil), model.Unknown, "", true, ""},
		{"unrecognised state", btFake(`{"SPBluetoothDataType":[{"controller_properties":{"controller_state":"attrib_weird"}}]}`, 0, nil), model.Unknown, "", true, ""},
		{"missing controller state", btFake(`{"SPBluetoothDataType":[{}]}`, 0, nil), model.Unknown, "", true, ""},
		{"non-zero exit", btFake("", 1, nil), model.Unknown, "", false, "system_profiler exit 1"},
		{"runner error", btFake("", 0, errors.New("boom")), model.Unknown, "", false, "boom"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Bluetooth(context.Background(), c.fake)
			if got.ID != "bluetooth" || got.Label != "Bluetooth" || got.Hint != "System Settings → Bluetooth" {
				t.Errorf("identity = %+v", got)
			}
			if got.State != c.state {
				t.Errorf("state = %q, want %q", got.State, c.state)
			}
			if got.Detail != c.detail {
				t.Errorf("detail = %q, want %q", got.Detail, c.detail)
			}
			if got.Inferred {
				t.Error("Inferred = true, want false")
			}
			switch {
			case c.wantErr != "":
				if got.Err != c.wantErr {
					t.Errorf("err = %q, want %q", got.Err, c.wantErr)
				}
			case c.errNonZero:
				if got.Err == "" {
					t.Error("err is empty, want a reason")
				}
			default:
				if got.Err != "" {
					t.Errorf("err = %q, want empty", got.Err)
				}
			}
		})
	}
}

func TestAirPlay(t *testing.T) {
	hint := "System Settings → General → AirDrop & Handoff → AirPlay Receiver"
	cases := []struct {
		name      string
		listeners []model.Listener
		err       error
		state     model.Tri
		inferred  bool
		wantErr   string
	}{
		{
			"control center on 7000 is on",
			[]model.Listener{{Port: 22, Command: "launchd"}, {Port: 7000, Command: "ControlCenter"}},
			nil, model.On, false, "",
		},
		{
			"no matching listener is off and inferred",
			[]model.Listener{{Port: 7000, Command: "other"}, {Port: 5000, Command: "ControlCenter"}},
			nil, model.Off, true, "",
		},
		{"no listeners at all is off and inferred", nil, nil, model.Off, true, ""},
		{
			"listeners error is unknown",
			[]model.Listener{{Port: 7000, Command: "ControlCenter"}},
			errors.New("lsof failed"), model.Unknown, false, "lsof failed",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := AirPlay(c.listeners, c.err)
			if got.ID != "airplay_receiver" || got.Label != "AirPlay Receiver" || got.Hint != hint {
				t.Errorf("identity = %+v", got)
			}
			if got.State != c.state || got.Inferred != c.inferred || got.Err != c.wantErr {
				t.Errorf("got state=%q inferred=%v err=%q, want %q/%v/%q",
					got.State, got.Inferred, got.Err, c.state, c.inferred, c.wantErr)
			}
		})
	}
}

func TestAll(t *testing.T) {
	f := fakeAll(runner.FakeResponse{ExitCode: 0})
	f.Responses[btKey] = runner.FakeResponse{Stdout: []byte(readFixture(t, "bluetooth_on.json"))}
	got := All(context.Background(), f, []model.Listener{{Port: 7000, Command: "ControlCenter"}}, nil)

	want := []struct{ id, label, hint string }{
		{"remote_login", "Remote Login", "System Settings → General → Sharing → Remote Login"},
		{"screen_sharing", "Screen Sharing", "System Settings → General → Sharing → Screen Sharing"},
		{"file_sharing", "File Sharing", "System Settings → General → Sharing → File Sharing"},
		{"remote_apple_events", "Remote Apple Events", "System Settings → General → Sharing → Remote Application Scripting"},
		{"airplay_receiver", "AirPlay Receiver", "System Settings → General → AirDrop & Handoff → AirPlay Receiver"},
		{"bluetooth", "Bluetooth", "System Settings → Bluetooth"},
	}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	for i, w := range want {
		if got[i].ID != w.id || got[i].Label != w.label || got[i].Hint != w.hint {
			t.Errorf("row %d = %+v, want %+v", i, got[i], w)
		}
		if got[i].State != model.On {
			t.Errorf("row %d (%s) state = %q, want on", i, w.id, got[i].State)
		}
	}
}
