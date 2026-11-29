// Package network reports everything that can sit in the traffic path of this Mac:
// proxy settings, VPNs, DNS resolvers, default routes, tunnel interfaces, the
// application firewall, extra CA certificates and managed network payloads. Every
// source is read independently; one that cannot be read carries its own error.
// The only code here that opens a network connection is DialChain (tlscheck.go).
package network

import (
	"context"
	"crypto/x509"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/phspagiari/onair/internal/model"
	"github.com/phspagiari/onair/internal/runner"
)

const (
	ScutilPath     = "/usr/sbin/scutil"
	NetstatPath    = "/usr/sbin/netstat"
	IfconfigPath   = "/sbin/ifconfig"
	FirewallPath   = "/usr/libexec/ApplicationFirewall/socketfilterfw"
	SecurityPath   = "/usr/bin/security"
	SystemKeychain = "/Library/Keychains/System.keychain"

	commandTimeout = 5 * time.Second
	casTimeout     = 10 * time.Second

	networkExtension = "network_extension"
)

// NetworkPayloadTypes are the configuration-profile payload types that can change
// where traffic goes or what is trusted.
var NetworkPayloadTypes = []string{
	"com.apple.webcontent-filter", "com.apple.vpn.managed", "com.apple.vpn.managed.applayer",
	"com.apple.dnsProxy.managed", "com.apple.dnsSettings.managed", "com.apple.proxy.http.global",
	"com.apple.relay.managed", "com.apple.security.root", "com.apple.security.pem", "com.apple.security.pkcs1",
}

// keyValues reads `Key : value` lines. The first occurrence of a key wins; nested
// entries such as "0 : *.local" are harmless extra keys.
func keyValues(out []byte) map[string]string {
	kv := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), " : ")
		if !ok {
			continue
		}
		if _, seen := kv[k]; !seen {
			kv[k] = strings.TrimSpace(v)
		}
	}
	return kv
}

// ParseProxy reads `scutil --proxy`. The proxy is enabled when any of HTTPEnable,
// HTTPSEnable, SOCKSEnable, ProxyAutoConfigEnable or ProxyAutoDiscoveryEnable is 1;
// each detail line is listed only when its own switch is 1. Output without a
// <dictionary> is an unknown reading.
func ParseProxy(out []byte) model.Proxy {
	p := model.Proxy{Details: []string{}}
	if !strings.Contains(string(out), "<dictionary>") {
		p.Err = "no <dictionary> in scutil --proxy output"
		return p
	}
	p.Known = true
	kv := keyValues(out)
	on := func(k string) bool { return kv[k] == "1" }
	hostPort := func(label, host, port string) {
		p.Details = append(p.Details, fmt.Sprintf("%s %s:%s", label, kv[host], kv[port]))
	}
	if on("HTTPEnable") {
		hostPort("HTTP", "HTTPProxy", "HTTPPort")
	}
	if on("HTTPSEnable") {
		hostPort("HTTPS", "HTTPSProxy", "HTTPSPort")
	}
	if on("SOCKSEnable") {
		hostPort("SOCKS", "SOCKSProxy", "SOCKSPort")
	}
	if on("ProxyAutoConfigEnable") {
		p.Details = append(p.Details, "PAC "+kv["ProxyAutoConfigURLString"])
	}
	if on("ProxyAutoDiscoveryEnable") {
		p.Details = append(p.Details, "auto-discovery")
	}
	p.Enabled = len(p.Details) > 0
	return p
}

// A service line: `* (Disconnected)   <uuid> VPN (com.example.vpn) "Corp VPN"   [VPN:com.example.vpn]`.
// State is the first parentheses, Name the quoted text, Type the trailing brackets
// with a leading "VPN:" removed.
var (
	vpnServiceStart = regexp.MustCompile(`^\s*\*?\s*\(`)
	vpnLine         = regexp.MustCompile(`^\s*\*?\s*\(([^)]*)\)\s+.*?"([^"]*)"\s+\[([^\]]*)\]\s*$`)
)

// ParseVPNs reads `scutil --nc list`; lines that are not services are ignored.
func ParseVPNs(out []byte) []model.VPN {
	vpns, _ := parseVPNs(out)
	return vpns
}

// parseVPNs also counts the lines that look like a service (they start with the
// parenthesised state) but could not be parsed.
func parseVPNs(out []byte) (vpns []model.VPN, unparsed int) {
	vpns = []model.VPN{}
	for _, line := range strings.Split(string(out), "\n") {
		if !vpnServiceStart.MatchString(line) {
			continue
		}
		m := vpnLine.FindStringSubmatch(line)
		if m == nil {
			unparsed++
			continue
		}
		vpns = append(vpns, model.VPN{State: m[1], Name: m[2], Type: strings.TrimPrefix(m[3], "VPN:")})
	}
	return vpns, unparsed
}

// ParseDNS reads `scutil --dns`: resolvers that have at least one nameserver. The
// output repeats the list under the scoped-queries heading, so resolvers are
// de-duplicated on (nameservers, domain, interface).
func ParseDNS(out []byte) []model.Resolver {
	resolvers := []model.Resolver{}
	seen := map[string]bool{}
	var cur *model.Resolver
	flush := func() {
		if cur == nil {
			return
		}
		if len(cur.Nameservers) > 0 {
			key := strings.Join(cur.Nameservers, ",") + "|" + cur.Domain + "|" + cur.Interface
			if !seen[key] {
				seen[key] = true
				resolvers = append(resolvers, *cur)
			}
		}
		cur = nil
	}
	for _, line := range strings.Split(string(out), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "resolver #"):
			flush()
			cur = &model.Resolver{Nameservers: []string{}}
			continue
		case strings.HasPrefix(trimmed, "DNS configuration"):
			flush()
			continue
		}
		if cur == nil {
			continue
		}
		k, v, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch {
		case strings.HasPrefix(k, "nameserver["):
			if v != "" {
				cur.Nameservers = append(cur.Nameservers, v)
			}
		case k == "domain":
			cur.Domain = v
		case k == "if_index":
			// "7 (en1)"
			if i := strings.Index(v, "("); i >= 0 && strings.HasSuffix(v, ")") {
				cur.Interface = v[i+1 : len(v)-1]
			}
		}
	}
	flush()
	return resolvers
}

// ParseRoutes reads `netstat -rn -f inet`: default routes with an IP gateway.
func ParseRoutes(out []byte) []model.Route {
	routes := []model.Route{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || f[0] != "default" || strings.HasPrefix(f[1], "link#") {
			continue
		}
		routes = append(routes, model.Route{Gateway: f[1], Interface: f[3]})
	}
	return routes
}

var tunnelPrefixes = []string{"utun", "ipsec", "ppp", "tun", "tap"}

// ParseTunnels reads `ifconfig -l`: the interfaces that are tunnels, in input order.
func ParseTunnels(out []byte) []string {
	tunnels := []string{}
	for _, ifc := range strings.Fields(string(out)) {
		for _, p := range tunnelPrefixes {
			if strings.HasPrefix(ifc, p) {
				tunnels = append(tunnels, ifc)
				break
			}
		}
	}
	return tunnels
}

// ParseFirewall reads `socketfilterfw --getglobalstate`. ok is false when the state
// is not one of 0, 1 or 2.
func ParseFirewall(out []byte) (state model.Tri, detail string, ok bool) {
	s := string(out)
	switch {
	case strings.Contains(s, "(State = 0)"):
		return model.Off, "", true
	case strings.Contains(s, "(State = 1)"):
		return model.On, "", true
	case strings.Contains(s, "(State = 2)"):
		return model.On, "block all", true
	}
	return "", "", false
}

// ManagedPayloads is the sorted, unique set of NetworkPayloadTypes found in profiles.
func ManagedPayloads(profiles []model.Profile) []string {
	interesting := map[string]bool{}
	for _, t := range NetworkPayloadTypes {
		interesting[t] = true
	}
	found := map[string]bool{}
	for _, p := range profiles {
		for _, t := range p.PayloadTypes {
			if interesting[t] {
				found[t] = true
			}
		}
	}
	out := make([]string, 0, len(found))
	for t := range found {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// hasLinePrefix reports whether any line of out starts with prefix.
func hasLinePrefix(out []byte, prefix string) bool {
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

// run executes a command with its own timeout; a non-zero exit is an error.
func run(ctx context.Context, r runner.Runner, timeout time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := r.Run(ctx, name, args...)
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 {
		return nil, fmt.Errorf("%s exit %d", path.Base(name), res.ExitCode)
	}
	return res.Stdout, nil
}

// pathWords in a name or bundle id mark an extension that can sit in the traffic path
// whatever category macOS lists it under (a per-app proxy can appear under endpoint_security).
var pathWords = []string{"proxy", "vpn", "filter", "tunnel", "dns"}

// inTrafficPath is true for every network_extension, and for any other extension whose
// name or bundle id contains one of pathWords, case-insensitively.
func inTrafficPath(e model.SystemExtension) bool {
	if e.Category == networkExtension {
		return true
	}
	text := strings.ToLower(e.Name + " " + e.BundleID)
	for _, w := range pathWords {
		if strings.Contains(text, w) {
			return true
		}
	}
	return false
}

// Collect runs every command (5s each; the keychain read 10s) and never fails as a
// whole: a source that cannot be read sets only its own error field. exts and extsErr
// come from sysext.List, profiles and profilesErr from management.Collect; only
// network_extension entries and the ones named like a proxy, VPN, filter, tunnel or DNS
// component are kept (see inTrafficPath). The second result is the raw CA certificates
// for CheckTLS. Every slice in the result is non-nil.
func Collect(ctx context.Context, r runner.Runner, exts []model.SystemExtension, extsErr error, profiles []model.Profile, profilesErr error) (model.Network, []*x509.Certificate) {
	n := model.Network{
		Proxy:           model.Proxy{Details: []string{}},
		VPNs:            []model.VPN{},
		Extensions:      []model.SystemExtension{},
		ManagedPayloads: []string{},
		CAs:             []model.CACert{},
		DNS:             []model.Resolver{},
		Routes:          []model.Route{},
		Tunnels:         []string{},
		Firewall:        model.Unknown,
		TLS:             []model.TLSResult{},
	}
	raw := []*x509.Certificate{}

	if extsErr != nil {
		n.ExtensionsErr = extsErr.Error()
	} else {
		for _, e := range exts {
			if inTrafficPath(e) {
				n.Extensions = append(n.Extensions, e)
			}
		}
	}
	if profilesErr != nil {
		n.ManagedPayloadsErr = profilesErr.Error()
	} else {
		n.ManagedPayloads = ManagedPayloads(profiles)
	}

	// Each goroutine writes only its own fields.
	var wg sync.WaitGroup
	do := func(f func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f()
		}()
	}
	do(func() {
		out, err := run(ctx, r, commandTimeout, ScutilPath, "--proxy")
		if err != nil {
			n.Proxy = model.Proxy{Details: []string{}, Err: err.Error()}
			return
		}
		n.Proxy = ParseProxy(out)
	})
	do(func() {
		out, err := run(ctx, r, commandTimeout, ScutilPath, "--nc", "list")
		if err != nil {
			n.VPNsErr = err.Error()
			return
		}
		if !strings.Contains(string(out), "Available network connection services") {
			n.VPNsErr = "unrecognised scutil --nc list output"
			return
		}
		vpns, unparsed := parseVPNs(out)
		n.VPNs = vpns
		if unparsed > 0 {
			n.VPNsErr = fmt.Sprintf("%d unrecognised service line(s)", unparsed)
		}
	})
	do(func() {
		out, err := run(ctx, r, commandTimeout, ScutilPath, "--dns")
		if err != nil {
			n.DNSErr = err.Error()
			return
		}
		if !strings.Contains(string(out), "DNS configuration") {
			n.DNSErr = "unrecognised scutil --dns output"
			return
		}
		n.DNS = ParseDNS(out)
	})
	do(func() {
		out, err := run(ctx, r, commandTimeout, NetstatPath, "-rn", "-f", "inet")
		if err != nil {
			n.RoutesErr = err.Error()
			return
		}
		if !hasLinePrefix(out, "Destination") {
			n.RoutesErr = "unrecognised netstat output"
			return
		}
		n.Routes = ParseRoutes(out)
	})
	do(func() {
		out, err := run(ctx, r, commandTimeout, IfconfigPath, "-l")
		if err != nil {
			n.TunnelsErr = err.Error()
			return
		}
		if len(strings.Fields(string(out))) == 0 { // a Mac always lists at least lo0
			n.TunnelsErr = "empty ifconfig -l output"
			return
		}
		n.Tunnels = ParseTunnels(out)
	})
	do(func() {
		out, err := run(ctx, r, commandTimeout, FirewallPath, "--getglobalstate")
		if err != nil {
			n.FirewallErr = err.Error()
			return
		}
		state, detail, ok := ParseFirewall(out)
		if !ok {
			n.FirewallErr = "unrecognised socketfilterfw output"
			return
		}
		n.Firewall, n.FirewallDetail = state, detail
	})
	do(func() {
		// CAs returns the certificates that did parse alongside a partial-failure error.
		shown, certs, err := CAs(ctx, r)
		if err != nil {
			n.CAsErr = err.Error()
		}
		if shown != nil {
			n.CAs, raw = shown, certs
		}
	})
	wg.Wait()
	return n, raw
}
