package collect

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/phspagiari/onair/internal/model"
)

func TestEmptySlicesNormalisesNewFields(t *testing.T) {
	var s model.Snapshot
	EmptySlices(&s)
	n, err := json.Marshal(s.Network)
	if err != nil {
		t.Fatal(err)
	}
	m, err := json.Marshal(s.Management)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(n), "null") || strings.Contains(string(m), "null") {
		t.Errorf("JSON contains null:\n%s\n%s", n, m)
	}
}

func TestEmptySlicesNormalisesResolverNameservers(t *testing.T) {
	s := model.Snapshot{Network: model.Network{DNS: []model.Resolver{
		{Domain: "corp.example.com"},
		{Nameservers: []string{"192.168.10.1"}, Interface: "en1"},
	}}}
	EmptySlices(&s)
	if ns := s.Network.DNS[0].Nameservers; ns == nil || len(ns) != 0 {
		t.Errorf("Nameservers = %#v, want empty non-nil", ns)
	}
	if got := s.Network.DNS[1].Nameservers; !reflect.DeepEqual(got, []string{"192.168.10.1"}) {
		t.Errorf("Nameservers = %v, content lost", got)
	}
	b, err := json.Marshal(s.Network)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "null") {
		t.Errorf("JSON contains null: %s", b)
	}
}

func TestEmptySlicesKeepsContent(t *testing.T) {
	s := model.Snapshot{
		Network: model.Network{
			Proxy: model.Proxy{Details: []string{"auto-discovery"}},
			VPNs:  []model.VPN{{Name: "Example VPN"}},
		},
		Management: model.Management{
			Profiles: []model.Profile{{Name: "a"}, {Name: "b", PayloadTypes: []string{"com.apple.x"}}},
		},
	}
	EmptySlices(&s)
	if len(s.Network.Proxy.Details) != 1 || len(s.Network.VPNs) != 1 {
		t.Errorf("content lost: %+v", s.Network)
	}
	if p := s.Management.Profiles[0].PayloadTypes; p == nil || len(p) != 0 {
		t.Errorf("PayloadTypes = %#v, want empty non-nil", p)
	}
	if got := s.Management.Profiles[1].PayloadTypes; !reflect.DeepEqual(got, []string{"com.apple.x"}) {
		t.Errorf("PayloadTypes = %v", got)
	}
}
