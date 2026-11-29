package model

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestKindLabel(t *testing.T) {
	cases := map[Kind]string{
		KindCamera: "Camera",
		KindMic:    "Microphone",
		KindScreen: "Screen",
		KindAudio:  "System audio",
		"loc":      "loc",
	}
	for k, want := range cases {
		if got := k.Label(); got != want {
			t.Errorf("Kind(%q).Label() = %q, want %q", k, got, want)
		}
	}
}

func TestSnapshotNetworkAndManagementJSONRoundTrip(t *testing.T) {
	at := time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)
	checked := at.Add(time.Minute)
	ext := SystemExtension{
		Category: "network_extension", TeamID: "AAAAAAAAAA", BundleID: "com.example.vpn.nwextension",
		Version: "3.2.1/3210", Name: "example-vpn", State: "activated enabled", Enabled: true, Active: true,
	}
	in := Snapshot{
		TakenAt: at,
		Host:    "mbp",
		Sensors: SensorState{
			Known: true,
			Active: []Hold{{
				Kind: KindCamera, BundleID: "com.example.browser", Name: "Example Browser",
				Since: at, SinceKnown: true, PIDs: []int{105},
				Via: &Via{Origin: "https://meet.example.com", Profile: "Work", PID: 106, LastUsed: at, Confidence: ConfLikely},
			}},
			History: []Interval{},
			AsOf:    at,
		},
		Services:  []Service{},
		Listeners: []Listener{},
		Network: Network{
			Proxy:           Proxy{Known: true, Enabled: true, Details: []string{"HTTPS proxy.example.com:8080"}},
			VPNs:            []VPN{{Name: "Example VPN", Type: "com.example.vpn", State: "Connected"}},
			Extensions:      []SystemExtension{ext},
			ManagedPayloads: []string{"com.apple.vpn.managed.applayer"},
			CAs:             []CACert{{Subject: "Example Root CA", Organization: "Example Corp", NotAfter: at, SelfSigned: true}},
			DNS:             []Resolver{{Nameservers: []string{"192.0.2.53"}, Domain: "example.com", Interface: "en0"}},
			Routes:          []Route{{Gateway: "192.0.2.1", Interface: "en0"}},
			Tunnels:         []string{"utun3"},
			Firewall:        On,
			FirewallDetail:  "block all",
			TLS:             []TLSResult{{Host: "example.com", LocalCA: "Example Root CA", IssuerOrg: "Example Corp", IssuerCN: "Example Issuing CA"}},
			TLSCheckedAt:    &checked,
		},
		Management: Management{
			Enrollment: Enrollment{Known: true, Enrolled: true, UserApproved: true, Server: "mdm.example.com"},
			Profiles: []Profile{{
				Name: "Example VPN", Organization: "Example Corp", Identifier: "com.example.mdm.vpn",
				InstallDate: "2026-02-03 04:05:06 +0000", RemovalDisallowed: true,
				PayloadTypes: []string{"com.apple.vpn.managed.applayer"},
			}},
			ManagedDomains: []string{"com.example.app"},
			Extensions:     []SystemExtension{},
		},
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"via"`, `"network"`, `"management"`, `"tls_checked_at"`, `"managed_payloads"`, `"removal_disallowed"`} {
		if !strings.Contains(string(b), key) {
			t.Errorf("JSON missing key %s: %s", key, b)
		}
	}
	var out Snapshot
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Errorf("round trip mismatch:\n in: %+v\nout: %+v", in, out)
	}
}

func TestHoldViaOmittedWhenNil(t *testing.T) {
	b, err := json.Marshal(Hold{Kind: KindMic})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"via"`) {
		t.Errorf("nil Via must be omitted: %s", b)
	}
}

func TestHoldHolderPIDJSON(t *testing.T) {
	b, err := json.Marshal(Hold{Kind: KindMic})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "holder_pid") {
		t.Errorf("zero HolderPID must be omitted: %s", b)
	}
	b, err = json.Marshal(Hold{Kind: KindMic, PIDs: []int{1, 2}, HolderPID: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"holder_pid":2`) {
		t.Errorf("HolderPID missing: %s", b)
	}
	var back Hold
	if err := json.Unmarshal(b, &back); err != nil || back.HolderPID != 2 {
		t.Errorf("round trip: %+v, %v", back, err)
	}
}

func TestSnapshotJSONRoundTrip(t *testing.T) {
	at := time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)
	in := Snapshot{
		TakenAt: at,
		Host:    "mbp",
		Sensors: SensorState{
			Known: true,
			Active: []Hold{{
				Kind: KindCamera, BundleID: "com.google.Chrome", Name: "Google Chrome",
				Since: at, SinceKnown: true, PIDs: []int{105},
			}},
			History: []Interval{},
			AsOf:    at,
		},
		Services:          []Service{{ID: "remote_login", Label: "Remote Login", State: On, Hint: "x"}},
		Listeners:         []Listener{{Port: 7000, Bind: "*", Scope: "all", Command: "ControlCenter", PID: 1240, User: "me"}},
		ListenersComplete: true,
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"taken_at"`, `"bundle_id"`, `"since_known"`, `"listeners_complete"`} {
		if !strings.Contains(string(b), key) {
			t.Errorf("JSON missing key %s: %s", key, b)
		}
	}
	var out Snapshot
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Errorf("round trip mismatch:\n in: %+v\nout: %+v", in, out)
	}
}
