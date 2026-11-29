package network

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/phspagiari/onair/internal/model"
	"github.com/phspagiari/onair/internal/runner"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseProxy(t *testing.T) {
	tests := []struct {
		name string
		out  []byte
		want model.Proxy
	}{
		{"none", fixture(t, "proxy_none.txt"), model.Proxy{Known: true, Details: []string{}}},
		{"http and https", fixture(t, "proxy_http.txt"), model.Proxy{Known: true, Enabled: true, Details: []string{
			"HTTP proxy.example.com:8080", "HTTPS secure-proxy.example.com:8443"}}},
		{"pac", fixture(t, "proxy_pac.txt"), model.Proxy{Known: true, Enabled: true, Details: []string{
			"PAC http://pac.example.com/proxy.pac"}}},
		{"auto-discovery", fixture(t, "proxy_autodiscovery.txt"), model.Proxy{Known: true, Enabled: true, Details: []string{
			"auto-discovery"}}},
		{"socks", []byte("<dictionary> {\n  SOCKSEnable : 1\n  SOCKSPort : 1080\n  SOCKSProxy : socks.example.com\n}\n"),
			model.Proxy{Known: true, Enabled: true, Details: []string{"SOCKS socks.example.com:1080"}}},
		{"garbage", []byte("scutil: something went wrong\n"), model.Proxy{Details: []string{}, Err: "no <dictionary> in scutil --proxy output"}},
		{"empty", nil, model.Proxy{Details: []string{}, Err: "no <dictionary> in scutil --proxy output"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseProxy(tt.out)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestParseVPNs(t *testing.T) {
	tests := []struct {
		name string
		out  []byte
		want []model.VPN
	}{
		{"mixed", fixture(t, "vpn.txt"), []model.VPN{
			{Name: "Corp VPN", Type: "com.example.vpn", State: "Disconnected"},
			{Name: "Lab Tunnel", Type: "com.example.tunnel", State: "Connected"},
			{Name: "Office IPSec", Type: "IPSec", State: "Disconnected"},
		}},
		{"built-in types", fixture(t, "vpn_builtin.txt"), []model.VPN{
			{Name: "Office IPSec", Type: "IPSec", State: "Disconnected"},
			{Name: "Branch L2TP", Type: "PPP:L2TP", State: "Connected"},
		}},
		{"unparseable line is skipped", fixture(t, "vpn_bad.txt"), []model.VPN{
			{Name: "Corp VPN", Type: "com.example.vpn", State: "Disconnected"},
		}},
		{"no services", fixture(t, "vpn_none.txt"), []model.VPN{}},
		{"empty", nil, []model.VPN{}},
		{"connected single", []byte("* (Connected)  AAAA VPN (com.example.vpn) \"Corp (EU) VPN\"  [VPN:com.example.vpn]\n"),
			[]model.VPN{{Name: "Corp (EU) VPN", Type: "com.example.vpn", State: "Connected"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseVPNs(tt.out)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestParseVPNsCountsUnparsedServiceLines(t *testing.T) {
	cases := []struct {
		fixture string
		want    int
	}{{"vpn.txt", 0}, {"vpn_builtin.txt", 0}, {"vpn_none.txt", 0}, {"vpn_bad.txt", 1}}
	for _, c := range cases {
		if _, got := parseVPNs(fixture(t, c.fixture)); got != c.want {
			t.Errorf("%s: unparsed = %d, want %d", c.fixture, got, c.want)
		}
	}
}

func TestCollectKeepsParsedVPNsAndFlagsUnparsedLines(t *testing.T) {
	resp := okResponses(t)
	resp[kVPN] = runner.FakeResponse{Stdout: fixture(t, "vpn_bad.txt")}
	exts, profiles := collectInputs()
	n, _ := Collect(context.Background(), &runner.Fake{Responses: resp}, exts, nil, profiles, nil)
	if len(n.VPNs) != 1 || n.VPNs[0].Name != "Corp VPN" {
		t.Errorf("parsed service lost: %+v", n.VPNs)
	}
	if n.VPNsErr != "1 unrecognised service line(s)" {
		t.Errorf("VPNsErr = %q", n.VPNsErr)
	}
}

func TestParseDNS(t *testing.T) {
	got := ParseDNS(fixture(t, "dns.txt"))
	want := []model.Resolver{
		{Nameservers: []string{"10.0.0.2", "10.0.0.3"}, Interface: "en0"},
		{Nameservers: []string{"192.168.10.1"}, Domain: "corp.example.com", Interface: "en1"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	if got := ParseDNS(nil); got == nil || len(got) != 0 {
		t.Errorf("empty input: got %#v, want empty non-nil", got)
	}
}

func TestParseRoutes(t *testing.T) {
	got := ParseRoutes(fixture(t, "routes.txt"))
	want := []model.Route{
		{Gateway: "192.168.1.1", Interface: "en0"},
		{Gateway: "10.8.0.1", Interface: "utun4"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	if got := ParseRoutes([]byte("default 10.0.0.1\n")); got == nil || len(got) != 0 {
		t.Errorf("short line: got %#v, want empty non-nil", got)
	}
}

func TestParseTunnels(t *testing.T) {
	tests := []struct {
		name string
		out  string
		want []string
	}{
		{"mixed", "lo0 gif0 stf0 en0 utun0 utun4 ipsec0 ppp0 tun1 tap2 bridge100 awdl0\n", []string{"utun0", "utun4", "ipsec0", "ppp0", "tun1", "tap2"}},
		{"none", "lo0 en0 awdl0\n", []string{}},
		{"empty", "", []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseTunnels([]byte(tt.out))
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %#v want %#v", got, tt.want)
			}
		})
	}
}

func TestParseFirewall(t *testing.T) {
	tests := []struct {
		name   string
		out    string
		state  model.Tri
		detail string
		ok     bool
	}{
		{"off", "Firewall is disabled. (State = 0)\n", model.Off, "", true},
		{"on", "Firewall is enabled. (State = 1)\n", model.On, "", true},
		{"block all", "Firewall is set to block all non-essential incoming connections. (State = 2)\n", model.On, "block all", true},
		{"other state", "Firewall is whatever. (State = 7)\n", "", "", false},
		{"garbage", "usage: socketfilterfw\n", "", "", false},
		{"empty", "", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state, detail, ok := ParseFirewall([]byte(tt.out))
			if ok != tt.ok || detail != tt.detail || (ok && state != tt.state) {
				t.Errorf("got (%q, %q, %v) want (%q, %q, %v)", state, detail, ok, tt.state, tt.detail, tt.ok)
			}
		})
	}
}

func TestManagedPayloads(t *testing.T) {
	profiles := []model.Profile{
		{Name: "a", PayloadTypes: []string{"com.apple.vpn.managed", "com.apple.wifi.managed", "com.apple.security.root"}},
		{Name: "b", PayloadTypes: []string{"com.apple.security.root", "com.apple.webcontent-filter", "com.apple.dock"}},
		{Name: "c"},
	}
	got := ManagedPayloads(profiles)
	want := []string{"com.apple.security.root", "com.apple.vpn.managed", "com.apple.webcontent-filter"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v want %#v", got, want)
	}
	if got := ManagedPayloads(nil); got == nil || len(got) != 0 {
		t.Errorf("nil profiles: got %#v, want empty non-nil", got)
	}
}

const (
	kProxy    = "/usr/sbin/scutil --proxy"
	kVPN      = "/usr/sbin/scutil --nc list"
	kDNS      = "/usr/sbin/scutil --dns"
	kRoutes   = "/usr/sbin/netstat -rn -f inet"
	kTunnels  = "/sbin/ifconfig -l"
	kFirewall = "/usr/libexec/ApplicationFirewall/socketfilterfw --getglobalstate"
	kCAs      = "/usr/bin/security find-certificate -a -p /Library/Keychains/System.keychain"
)

func okResponses(t *testing.T) map[string]runner.FakeResponse {
	t.Helper()
	pki := newPKI(t)
	pemBytes := pemOf(pki.root.cert)
	return map[string]runner.FakeResponse{
		kProxy:    {Stdout: fixture(t, "proxy_http.txt")},
		kVPN:      {Stdout: fixture(t, "vpn.txt")},
		kDNS:      {Stdout: fixture(t, "dns.txt")},
		kRoutes:   {Stdout: fixture(t, "routes.txt")},
		kTunnels:  {Stdout: []byte("lo0 en0 utun4\n")},
		kFirewall: {Stdout: []byte("Firewall is enabled. (State = 1)\n")},
		kCAs:      {Stdout: pemBytes},
	}
}

func collectInputs() ([]model.SystemExtension, []model.Profile) {
	exts := []model.SystemExtension{
		{Category: "network_extension", BundleID: "com.example.vpn.nwextension", Name: "Example VPN"},
		{Category: "endpoint_security", BundleID: "com.example.edr.sysext", Name: "Example EDR"},
	}
	profiles := []model.Profile{{Name: "Example Corp", PayloadTypes: []string{"com.apple.vpn.managed", "com.apple.dock"}}}
	return exts, profiles
}

func TestCollectAllOK(t *testing.T) {
	exts, profiles := collectInputs()
	n, raw := Collect(context.Background(), &runner.Fake{Responses: okResponses(t)}, exts, nil, profiles, nil)

	if !n.Proxy.Known || !n.Proxy.Enabled || len(n.VPNs) != 3 || len(n.DNS) != 2 || len(n.Routes) != 2 ||
		!reflect.DeepEqual(n.Tunnels, []string{"utun4"}) || n.Firewall != model.On || len(n.CAs) != 1 || len(raw) != 1 {
		t.Fatalf("unexpected network: %+v (raw %d)", n, len(raw))
	}
	if len(n.Extensions) != 1 || n.Extensions[0].Category != "network_extension" {
		t.Errorf("extensions = %+v, want only the network_extension", n.Extensions)
	}
	if !reflect.DeepEqual(n.ManagedPayloads, []string{"com.apple.vpn.managed"}) {
		t.Errorf("managed payloads = %v", n.ManagedPayloads)
	}
	if n.VPNsErr+n.ExtensionsErr+n.ManagedPayloadsErr+n.CAsErr+n.DNSErr+n.RoutesErr+n.TunnelsErr+n.FirewallErr != "" {
		t.Errorf("unexpected error fields: %+v", n)
	}
	if n.TLS == nil || n.TLSCheckedAt != nil {
		t.Errorf("TLS must be an empty non-nil slice and TLSCheckedAt nil: %#v %v", n.TLS, n.TLSCheckedAt)
	}
}

func TestCollectKeepsExtensionsThatLookLikeTrafficPath(t *testing.T) {
	exts := []model.SystemExtension{
		{Category: "network_extension", BundleID: "com.example.plain", Name: "Plain"},
		{Category: "endpoint_security", BundleID: "com.example.agent.PROXY", Name: "Agent"},
		{Category: "endpoint_security", BundleID: "com.example.edr", Name: "Example VPN Guard"},
		{Category: "endpoint_security", BundleID: "com.example.filtering", Name: "x"},
		{Category: "endpoint_security", BundleID: "com.example.t", Name: "Tunnel Thing"},
		{Category: "driver_extension", BundleID: "com.example.dnsmasq", Name: "d"},
		{Category: "endpoint_security", BundleID: "com.example.edr.sysext", Name: "Example EDR"},
		{Category: "cmio", BundleID: "com.example.camera", Name: "Camera"},
	}
	n, _ := Collect(context.Background(), &runner.Fake{Responses: okResponses(t)}, exts, nil, nil, nil)
	var got []string
	for _, e := range n.Extensions {
		got = append(got, e.BundleID)
	}
	want := []string{"com.example.plain", "com.example.agent.PROXY", "com.example.edr", "com.example.filtering", "com.example.t", "com.example.dnsmasq"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("extensions = %v, want %v", got, want)
	}
}

func TestCollectEachFailureIsIndependent(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name string
		key  string
		resp runner.FakeResponse
		// errOf returns the Err field this failure must set; empty means it must be set by check.
		errOf func(model.Network) string
		clean func(model.Network) bool // the failed field is empty / unknown
	}{
		{"proxy", kProxy, runner.FakeResponse{Err: boom}, func(n model.Network) string { return n.Proxy.Err }, func(n model.Network) bool { return !n.Proxy.Known && n.Proxy.Details != nil }},
		{"vpn", kVPN, runner.FakeResponse{ExitCode: 1}, func(n model.Network) string { return n.VPNsErr }, func(n model.Network) bool { return len(n.VPNs) == 0 && n.VPNs != nil }},
		{"dns", kDNS, runner.FakeResponse{Err: boom}, func(n model.Network) string { return n.DNSErr }, func(n model.Network) bool { return len(n.DNS) == 0 && n.DNS != nil }},
		{"routes", kRoutes, runner.FakeResponse{Err: boom}, func(n model.Network) string { return n.RoutesErr }, func(n model.Network) bool { return len(n.Routes) == 0 && n.Routes != nil }},
		{"tunnels", kTunnels, runner.FakeResponse{Err: boom}, func(n model.Network) string { return n.TunnelsErr }, func(n model.Network) bool { return len(n.Tunnels) == 0 && n.Tunnels != nil }},
		{"firewall exec", kFirewall, runner.FakeResponse{Err: boom}, func(n model.Network) string { return n.FirewallErr }, func(n model.Network) bool { return n.Firewall == model.Unknown }},
		{"firewall garbage", kFirewall, runner.FakeResponse{Stdout: []byte("nope\n")}, func(n model.Network) string { return n.FirewallErr }, func(n model.Network) bool { return n.Firewall == model.Unknown }},
		{"cas", kCAs, runner.FakeResponse{Err: boom}, func(n model.Network) string { return n.CAsErr }, func(n model.Network) bool { return len(n.CAs) == 0 && n.CAs != nil }},
		// exit 0 with output that is not the expected shape is unknown, never "none"
		{"vpn garbage", kVPN, runner.FakeResponse{Stdout: []byte("nope\n")}, func(n model.Network) string { return n.VPNsErr }, func(n model.Network) bool { return len(n.VPNs) == 0 && n.VPNs != nil }},
		{"vpn empty", kVPN, runner.FakeResponse{}, func(n model.Network) string { return n.VPNsErr }, func(n model.Network) bool { return len(n.VPNs) == 0 && n.VPNs != nil }},
		{"dns garbage", kDNS, runner.FakeResponse{Stdout: []byte("nope\n")}, func(n model.Network) string { return n.DNSErr }, func(n model.Network) bool { return len(n.DNS) == 0 && n.DNS != nil }},
		{"dns empty", kDNS, runner.FakeResponse{}, func(n model.Network) string { return n.DNSErr }, func(n model.Network) bool { return len(n.DNS) == 0 && n.DNS != nil }},
		{"routes garbage", kRoutes, runner.FakeResponse{Stdout: []byte("nope\n")}, func(n model.Network) string { return n.RoutesErr }, func(n model.Network) bool { return len(n.Routes) == 0 && n.Routes != nil }},
		{"routes empty", kRoutes, runner.FakeResponse{}, func(n model.Network) string { return n.RoutesErr }, func(n model.Network) bool { return len(n.Routes) == 0 && n.Routes != nil }},
		{"tunnels empty", kTunnels, runner.FakeResponse{}, func(n model.Network) string { return n.TunnelsErr }, func(n model.Network) bool { return len(n.Tunnels) == 0 && n.Tunnels != nil }},
		{"tunnels whitespace", kTunnels, runner.FakeResponse{Stdout: []byte(" \n")}, func(n model.Network) string { return n.TunnelsErr }, func(n model.Network) bool { return len(n.Tunnels) == 0 && n.Tunnels != nil }},
		{"cas garbage block", kCAs, runner.FakeResponse{Stdout: []byte("-----BEGIN CERTIFICATE-----\nbm90IGRlcg==\n-----END CERTIFICATE-----\n")}, func(n model.Network) string { return n.CAsErr }, func(n model.Network) bool { return len(n.CAs) == 0 && n.CAs != nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := okResponses(t)
			resp[tc.key] = tc.resp
			exts, profiles := collectInputs()
			n, raw := Collect(context.Background(), &runner.Fake{Responses: resp}, exts, nil, profiles, nil)

			if tc.errOf(n) == "" {
				t.Errorf("failing %s did not set its own error: %+v", tc.name, n)
			}
			if !tc.clean(n) {
				t.Errorf("failed field not empty/unknown: %+v", n)
			}
			if tc.key == kCAs && raw == nil {
				t.Errorf("raw certs must be non-nil even on failure")
			}
			// every other error field stays empty
			errs := map[string]string{
				"proxy": n.Proxy.Err, "vpn": n.VPNsErr, "dns": n.DNSErr, "routes": n.RoutesErr,
				"tunnels": n.TunnelsErr, "firewall": n.FirewallErr, "cas": n.CAsErr,
				"ext": n.ExtensionsErr, "payloads": n.ManagedPayloadsErr,
			}
			set := 0
			for _, v := range errs {
				if v != "" {
					set++
				}
			}
			if set != 1 {
				t.Errorf("want exactly one error field set, got %v", errs)
			}
			// the rest is still filled
			if tc.key != kProxy && !n.Proxy.Enabled {
				t.Errorf("proxy lost: %+v", n.Proxy)
			}
			if tc.key != kVPN && len(n.VPNs) != 3 {
				t.Errorf("vpns lost: %+v", n.VPNs)
			}
			if tc.key != kDNS && len(n.DNS) != 2 {
				t.Errorf("dns lost: %+v", n.DNS)
			}
			if tc.key != kRoutes && len(n.Routes) != 2 {
				t.Errorf("routes lost: %+v", n.Routes)
			}
			if tc.key != kTunnels && len(n.Tunnels) != 1 {
				t.Errorf("tunnels lost: %+v", n.Tunnels)
			}
			if tc.key != kFirewall && n.Firewall != model.On {
				t.Errorf("firewall lost: %q", n.Firewall)
			}
			if tc.key != kCAs && (len(n.CAs) != 1 || len(raw) != 1) {
				t.Errorf("cas lost: %+v", n.CAs)
			}
		})
	}
}

func TestCollectSuppliedErrors(t *testing.T) {
	exts, profiles := collectInputs()
	n, _ := Collect(context.Background(), &runner.Fake{Responses: okResponses(t)}, exts, errors.New("sysext failed"), profiles, errors.New("profiles failed"))
	if n.ExtensionsErr != "sysext failed" || n.ManagedPayloadsErr != "profiles failed" {
		t.Errorf("errors not carried: %+v", n)
	}
	if n.Extensions == nil || len(n.Extensions) != 0 || n.ManagedPayloads == nil || len(n.ManagedPayloads) != 0 {
		t.Errorf("lists must be empty non-nil: %#v %#v", n.Extensions, n.ManagedPayloads)
	}
}

func TestCollectNormalisesNilSlices(t *testing.T) {
	resp := map[string]runner.FakeResponse{
		kProxy: {Stdout: fixture(t, "proxy_none.txt")}, kVPN: {Stdout: fixture(t, "vpn_none.txt")},
		kDNS: {Stdout: []byte("DNS configuration\n")}, kRoutes: {Stdout: []byte("Routing tables\n\nInternet:\nDestination        Gateway            Flags               Netif Expire\n")},
		kTunnels: {Stdout: []byte("lo0\n")}, kFirewall: {Stdout: []byte("Firewall is disabled. (State = 0)\n")},
		kCAs: {Stdout: nil},
	}
	n, raw := Collect(context.Background(), &runner.Fake{Responses: resp}, nil, nil, nil, nil)
	if n.Proxy.Details == nil || n.VPNs == nil || n.Extensions == nil || n.ManagedPayloads == nil || n.CAs == nil ||
		n.DNS == nil || n.Routes == nil || n.Tunnels == nil || n.TLS == nil || raw == nil {
		t.Errorf("a slice is nil: %#v raw=%#v", n, raw)
	}
	if n.Firewall != model.Off {
		t.Errorf("firewall = %q", n.Firewall)
	}
}
