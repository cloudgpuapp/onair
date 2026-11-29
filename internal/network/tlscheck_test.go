package network

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

func chainOf(cs ...*testCert) []*x509.Certificate {
	out := make([]*x509.Certificate, len(cs))
	for i, c := range cs {
		out[i] = c.cert
	}
	return out
}

func TestCheckTLS(t *testing.T) {
	p := newPKI(t)
	local := []*x509.Certificate{p.root.cert}

	chains := map[string][]*x509.Certificate{
		"through-local-root":   chainOf(p.leaf, p.inter, p.root), // root itself is in the chain
		"only-intermediate":    chainOf(p.leaf, p.inter),         // only the intermediate's issuer is the local root
		"leaf-issued-by-local": chainOf(p.inter),                 // the intermediate presented alone: issuer is the root
		"unrelated":            chainOf(p.pubLeaf, p.pubInter),   // public-style
		"local-root-only":      {p.root.cert},                    // byte-equal to a local CA
		"empty":                {},
	}
	chain := func(_ context.Context, host string) ([]*x509.Certificate, error) {
		if host == "broken" {
			return nil, errors.New("dial tcp: i/o timeout\nsecond line")
		}
		return chains[host], nil
	}

	hosts := []string{"unrelated", "through-local-root", "broken", "only-intermediate", "leaf-issued-by-local", "local-root-only", "empty"}
	got := CheckTLS(context.Background(), chain, hosts, local)
	if len(got) != len(hosts) {
		t.Fatalf("got %d results for %d hosts", len(got), len(hosts))
	}
	for i, h := range hosts {
		if got[i].Host != h {
			t.Fatalf("result %d is for %q, want %q (input order)", i, got[i].Host, h)
		}
	}

	by := map[string]int{}
	for i, h := range hosts {
		by[h] = i
	}
	r := func(h string) int { return by[h] }

	if g := got[r("unrelated")]; g.LocalCA != "" || g.IssuerOrg != "Public Trust Example" || g.IssuerCN != "Public Issuing R3" || g.Err != "" {
		t.Errorf("unrelated = %+v", g)
	}
	if g := got[r("through-local-root")]; g.LocalCA != "Example Local Root CA" || g.IssuerOrg != "Example Corp" || g.IssuerCN != "Example Local Issuing CA" {
		t.Errorf("through-local-root = %+v (issuer must come from the leaf)", g)
	}
	if g := got[r("only-intermediate")]; g.LocalCA != "Example Local Root CA" {
		t.Errorf("only-intermediate = %+v", g)
	}
	if g := got[r("leaf-issued-by-local")]; g.LocalCA != "Example Local Root CA" {
		t.Errorf("leaf-issued-by-local = %+v", g)
	}
	if g := got[r("local-root-only")]; g.LocalCA != "Example Local Root CA" {
		t.Errorf("local-root-only (byte-equal) = %+v", g)
	}
	if g := got[r("broken")]; g.Err != "dial tcp: i/o timeout" || g.LocalCA != "" || g.IssuerOrg != "" || g.IssuerCN != "" {
		t.Errorf("broken = %+v (Err must be the first line)", g)
	}
	if g := got[r("empty")]; g.Err == "" {
		t.Errorf("empty chain must set Err: %+v", g)
	}
}

func TestCheckTLSRequiresAValidSignatureNotJustAName(t *testing.T) {
	p := newPKI(t)
	// Same subject DN as the genuine local root, different key.
	impostor := issue(t, name("Example Local Root CA", "Example Corp"), true, nil)
	if !bytes.Equal(impostor.cert.RawSubject, p.root.cert.RawSubject) {
		t.Fatal("test setup: impostor must have the same encoded subject as the root")
	}
	chain := func(context.Context, string) ([]*x509.Certificate, error) { return chainOf(p.leaf, p.inter), nil }

	got := CheckTLS(context.Background(), chain, []string{"h"}, []*x509.Certificate{impostor.cert})
	if got[0].LocalCA != "" {
		t.Errorf("name-only match with a failing signature must not match: %+v", got[0])
	}
	got = CheckTLS(context.Background(), chain, []string{"h"}, []*x509.Certificate{p.root.cert})
	if got[0].LocalCA != "Example Local Root CA" {
		t.Errorf("genuine chain must match: %+v", got[0])
	}
	// The impostor's presence next to the real root does not hide the real match.
	got = CheckTLS(context.Background(), chain, []string{"h"}, []*x509.Certificate{impostor.cert, p.root.cert})
	if got[0].LocalCA != "Example Local Root CA" {
		t.Errorf("genuine CA after an impostor must still match: %+v", got[0])
	}
}

func TestCheckTLSNoLocalCAs(t *testing.T) {
	p := newPKI(t)
	chain := func(context.Context, string) ([]*x509.Certificate, error) { return chainOf(p.leaf, p.inter), nil }
	got := CheckTLS(context.Background(), chain, []string{"a"}, nil)
	if got[0].LocalCA != "" || got[0].IssuerCN != "Example Local Issuing CA" {
		t.Errorf("got %+v", got[0])
	}
	if got := CheckTLS(context.Background(), chain, nil, nil); got == nil || len(got) != 0 {
		t.Errorf("no hosts: got %#v, want empty non-nil", got)
	}
}

func TestCheckTLSRunsHostsInParallelAndKeepsOrder(t *testing.T) {
	p := newPKI(t)
	started := make(chan string, 3)
	release := make(chan struct{})
	chain := func(_ context.Context, host string) ([]*x509.Certificate, error) {
		started <- host
		<-release // blocks until every host has started: fails (times out) if run serially
		return chainOf(p.pubLeaf), nil
	}
	done := make(chan []string, 1)
	go func() {
		res := CheckTLS(context.Background(), chain, []string{"h1", "h2", "h3"}, nil)
		out := []string{}
		for _, x := range res {
			out = append(out, x.Host)
		}
		done <- out
	}()
	for i := 0; i < 3; i++ {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("hosts did not start in parallel")
		}
	}
	close(release)
	if got := <-done; !reflect.DeepEqual(got, []string{"h1", "h2", "h3"}) {
		t.Errorf("order = %v", got)
	}
}

func TestDialChain(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("DialChain must not send any HTTP request")
	}))
	defer srv.Close()

	chain, err := dialChain(context.Background(), srv.Listener.Addr().String(), "example.com")
	if err != nil {
		t.Fatal(err)
	}
	if len(chain) == 0 || !chain[0].Equal(srv.Certificate()) {
		t.Fatalf("chain[0] is not the server's leaf: %d certs", len(chain))
	}

	// an address nobody listens on is an error, not a hang
	srv2 := httptest.NewTLSServer(http.NotFoundHandler())
	addr := srv2.Listener.Addr().String()
	srv2.Close()
	if _, err := dialChain(context.Background(), addr, "example.com"); err == nil {
		t.Error("dial to a closed port must fail")
	}
}
