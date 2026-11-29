package listeners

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

func TestArgs(t *testing.T) {
	want := []string{"+c", "0", "-nP", "-iTCP", "-sTCP:LISTEN", "-F", "pcLPtn"}
	if got := Args(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Args() = %v, want %v", got, want)
	}
}

func TestParseFixture(t *testing.T) {
	out, err := os.ReadFile("testdata/lsof.txt")
	if err != nil {
		t.Fatal(err)
	}
	got := Parse(out)

	want := model.Listener{Port: 7000, Bind: "*", Scope: "all", Command: "ControlCenter", PID: 1240, User: "alex"}
	n := 0
	port5000 := 0
	for _, l := range got {
		if l == want {
			n++
		}
		if l.PID == 1240 && l.Port == 5000 {
			port5000++
		}
	}
	if n != 1 {
		t.Errorf("port 7000 row appears %d times, want 1 (IPv4+IPv6 must merge)", n)
	}
	if port5000 != 1 {
		t.Errorf("port 5000 for pid 1240 appears %d times, want 1", port5000)
	}

	seenNonAll := false
	for _, l := range got {
		if l.Scope != "all" {
			seenNonAll = true
		} else if seenNonAll {
			t.Fatalf("an all-scope row follows a non-all row: %+v", l)
		}
	}
	if len(got) == 0 || got[0].Scope != "all" {
		t.Fatalf("expected all-scope rows first, got %+v", got)
	}
}

func TestParseLoopbackMerge(t *testing.T) {
	in := "p100\ncfoo\nLme\nf1\ntIPv4\nPTCP\nn127.0.0.1:8000\nf2\ntIPv6\nPTCP\nn[::1]:8000\n"
	got := Parse([]byte(in))
	want := []model.Listener{{Port: 8000, Bind: "127.0.0.1", Scope: "loopback", Command: "foo", PID: 100, User: "me"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestParseIPv6LoopbackKeepsBind(t *testing.T) {
	got := Parse([]byte("p1\ncx\nLu\nn[::1]:9\n"))
	if len(got) != 1 || got[0].Bind != "[::1]" || got[0].Scope != "loopback" {
		t.Fatalf("got %+v", got)
	}
}

func TestParseAddressScope(t *testing.T) {
	in := "p7\ncsrv\nLme\nn192.168.1.10:8080\nn[fe80::1]:8081\n"
	got := Parse([]byte(in))
	want := []model.Listener{
		{Port: 8080, Bind: "192.168.1.10", Scope: "address", Command: "srv", PID: 7, User: "me"},
		{Port: 8081, Bind: "[fe80::1]", Scope: "address", Command: "srv", PID: 7, User: "me"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestParseCommandWithSpaces(t *testing.T) {
	got := Parse([]byte("p5\ncGoogle Chrome Helper\nLme\nn127.0.0.1:1234\n"))
	if len(got) != 1 || got[0].Command != "Google Chrome Helper" {
		t.Fatalf("got %+v", got)
	}
}

func TestParseSkipsMalformedN(t *testing.T) {
	in := "p5\ncx\nLme\nnlocalhost\nn*:abc\nn*:\nn127.0.0.1:80\n"
	got := Parse([]byte(in))
	if len(got) != 1 || got[0].Port != 80 {
		t.Fatalf("got %+v, want only port 80", got)
	}
}

func TestParseEmpty(t *testing.T) {
	for _, in := range []string{"", "\n"} {
		got := Parse([]byte(in))
		if len(got) != 0 {
			t.Fatalf("Parse(%q) = %+v, want empty", in, got)
		}
	}
}

func TestParseSort(t *testing.T) {
	in := strings.Join([]string{
		"p3", "ca", "Lu", "n127.0.0.1:1",
		"p2", "cb", "Lu", "n10.0.0.1:5", "n*:9",
		"p1", "cc", "Lu", "n*:9", "n*:2",
	}, "\n") + "\n"
	got := Parse([]byte(in))
	type k struct {
		scope string
		port  int
		pid   int
	}
	var keys []k
	for _, l := range got {
		keys = append(keys, k{l.Scope, l.Port, l.PID})
	}
	want := []k{{"all", 2, 1}, {"all", 9, 1}, {"all", 9, 2}, {"address", 5, 2}, {"loopback", 1, 3}}
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("order = %v, want %v", keys, want)
	}
}

func fakeFor(resp runner.FakeResponse) *runner.Fake {
	return &runner.Fake{Responses: map[string]runner.FakeResponse{
		runner.Key(LsofPath, Args()...): resp,
	}}
}

func TestCollectExitZero(t *testing.T) {
	f := fakeFor(runner.FakeResponse{Stdout: []byte("p1\ncx\nLme\nn*:80\n")})
	got, err := Collect(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Port != 80 {
		t.Fatalf("got %+v", got)
	}
}

func TestCollectExitOneEmptyIsNoListeners(t *testing.T) {
	f := fakeFor(runner.FakeResponse{ExitCode: 1})
	got, err := Collect(context.Background(), f)
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("got %#v, want non-nil empty slice", got)
	}
}

func TestCollectErrors(t *testing.T) {
	cases := map[string]runner.FakeResponse{
		"exit 1 with stdout": {ExitCode: 1, Stdout: []byte("p1\n")},
		"exit 2":             {ExitCode: 2},
		"runner error":       {Err: errors.New("boom")},
	}
	for name, resp := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := Collect(context.Background(), fakeFor(resp))
			if err == nil {
				t.Fatalf("want error, got rows %+v", got)
			}
		})
	}
}
