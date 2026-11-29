package runner

import (
	"bufio"
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

func TestKey(t *testing.T) {
	if got := Key("lsof", "-n", "-P"); got != "lsof -n -P" {
		t.Errorf("got %q", got)
	}
	if got := Key("ps"); got != "ps" {
		t.Errorf("got %q", got)
	}
}

func TestExecRun(t *testing.T) {
	var r Runner = Exec{}
	ctx := context.Background()

	res, err := r.Run(ctx, "/bin/sh", "-c", "echo hi")
	if err != nil || res.ExitCode != 0 || string(res.Stdout) != "hi\n" {
		t.Errorf("echo: res=%+v err=%v", res, err)
	}

	res, err = r.Run(ctx, "/bin/sh", "-c", "exit 113")
	if err != nil || res.ExitCode != 113 {
		t.Errorf("exit 113: res=%+v err=%v", res, err)
	}

	if _, err = r.Run(ctx, "/nonexistent"); err == nil {
		t.Error("/nonexistent: expected error")
	}
}

func TestExecRunTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := Exec{}.Run(ctx, "/bin/sleep", "5")
	if err == nil {
		t.Error("expected error on timeout")
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %v, want < 1s", d)
	}
}

func TestExecRunStdin(t *testing.T) {
	res, err := Exec{}.RunStdin(context.Background(), []byte("hello"), "/bin/cat")
	if err != nil || res.ExitCode != 0 || string(res.Stdout) != "hello" {
		t.Errorf("res=%+v err=%v", res, err)
	}
}

func TestExecStream(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rc, err := Exec{}.Stream(ctx, "/bin/sh", "-c", "echo a; echo b; sleep 30")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()

	sc := bufio.NewScanner(rc)
	for _, want := range []string{"a", "b"} {
		if !sc.Scan() || sc.Text() != want {
			t.Fatalf("want line %q, got %q (err %v)", want, sc.Text(), sc.Err())
		}
	}

	cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(io.Discard, rc)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("reader did not return within 1s of cancel")
	}
}

func TestExecStreamCloseKills(t *testing.T) {
	rc, err := Exec{}.Stream(context.Background(), "/bin/sh", "-c", "echo a; sleep 30")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		rc.Close()
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Close did not return within 1s")
	}
}

func TestExecStreamCloseKillIsNotAnError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	rc, err := Exec{}.Stream(ctx, "/bin/sh", "-c", "echo a; sleep 30")
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := rc.Close(); err != nil {
		t.Errorf("Close after our own cancel = %v, want nil", err)
	}

	rc, err = Exec{}.Stream(context.Background(), "/bin/sh", "-c", "echo a; sleep 30")
	if err != nil {
		t.Fatal(err)
	}
	if err := rc.Close(); err != nil {
		t.Errorf("Close that kills a running child = %v, want nil", err)
	}
}

func TestExecStreamCloseReportsSelfExit(t *testing.T) {
	rc, err := Exec{}.Stream(context.Background(), "/bin/sh", "-c", "echo a; exit 3")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(rc); err != nil {
		t.Fatal(err)
	}
	if err := rc.Close(); err == nil || err.Error() != "exit status 3" {
		t.Errorf("Close = %v, want exit status 3", err)
	}

	rc, err = Exec{}.Stream(context.Background(), "/bin/sh", "-c", "echo a")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(rc)
	if err := rc.Close(); err != nil {
		t.Errorf("Close after a clean exit = %v, want nil", err)
	}
}

func TestFakeStreamCloseErrorAndOpenCount(t *testing.T) {
	f := &Fake{Responses: map[string]FakeResponse{
		"ends":  {Stdout: []byte("x\n"), StreamErr: errors.New("exit status 1")},
		"plain": {Stdout: []byte("y\n")},
	}}
	rc, err := f.Stream(context.Background(), "ends")
	if err != nil {
		t.Fatal(err)
	}
	if f.OpenStreams() != 1 {
		t.Errorf("OpenStreams = %d, want 1", f.OpenStreams())
	}
	_, _ = io.ReadAll(rc)
	if err := rc.Close(); err == nil || err.Error() != "exit status 1" {
		t.Errorf("Close = %v, want exit status 1", err)
	}
	_ = rc.Close() // idempotent
	if f.OpenStreams() != 0 {
		t.Errorf("OpenStreams = %d after Close, want 0", f.OpenStreams())
	}
	rc, _ = f.Stream(context.Background(), "plain")
	if err := rc.Close(); err != nil {
		t.Errorf("existing behaviour: Close = %v, want nil", err)
	}
}

func TestFakeStreamBlocksUntilContextDone(t *testing.T) {
	f := &Fake{Responses: map[string]FakeResponse{"hang": {Stdout: []byte("x\n"), Block: true}}}
	ctx, cancel := context.WithCancel(context.Background())
	rc, err := f.Stream(ctx, "hang")
	if err != nil {
		t.Fatal(err)
	}
	read := make(chan []byte)
	go func() { b, _ := io.ReadAll(rc); read <- b }()
	select {
	case <-read:
		t.Fatal("a blocking stream ended before its context was cancelled")
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	select {
	case b := <-read:
		if string(b) != "x\n" {
			t.Errorf("read %q", b)
		}
	case <-time.After(time.Second):
		t.Fatal("Read did not return after the context was cancelled")
	}
	rc.Close()
	if f.OpenStreams() != 0 {
		t.Errorf("OpenStreams = %d, want 0", f.OpenStreams())
	}
}

func TestExecStreamStartError(t *testing.T) {
	if _, err := (Exec{}).Stream(context.Background(), "/nonexistent"); err == nil {
		t.Error("expected error")
	}
}

func TestFake(t *testing.T) {
	f := &Fake{Responses: map[string]FakeResponse{
		"launchctl print system/x": {Stdout: []byte("out"), ExitCode: 113},
		"boom":                     {Err: errors.New("boom")},
		"cat":                      {Stdout: []byte("c")},
		"stream a":                 {Stdout: []byte("l1\nl2\n")},
	}}
	ctx := context.Background()

	res, err := f.Run(ctx, "launchctl", "print", "system/x")
	if err != nil || res.ExitCode != 113 || string(res.Stdout) != "out" {
		t.Errorf("res=%+v err=%v", res, err)
	}

	if _, err = f.Run(ctx, "boom"); err == nil || err.Error() != "boom" {
		t.Errorf("err=%v", err)
	}

	_, err = f.Run(ctx, "nope", "x")
	if err == nil || err.Error() != "unexpected command: nope x" {
		t.Errorf("err=%v", err)
	}

	if _, err = f.RunStdin(ctx, []byte("in"), "cat"); err != nil {
		t.Fatal(err)
	}
	if string(f.Stdin["cat"]) != "in" {
		t.Errorf("stdin=%q", f.Stdin["cat"])
	}

	rc, err := f.Stream(ctx, "stream", "a")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "l1\nl2\n" {
		t.Errorf("stream=%q", b)
	}
	if _, err = f.Stream(ctx, "unknown"); err == nil {
		t.Error("expected error for unknown stream")
	}

	want := []string{"launchctl print system/x", "boom", "nope x", "cat", "stream a", "unknown"}
	if len(f.Calls) != len(want) {
		t.Fatalf("calls=%v", f.Calls)
	}
	for i := range want {
		if f.Calls[i] != want[i] {
			t.Errorf("calls[%d]=%q want %q", i, f.Calls[i], want[i])
		}
	}
}
