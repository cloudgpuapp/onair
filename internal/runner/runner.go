// Package runner is the seam between collectors and the operating system.
// Collectors depend on Runner; tests substitute Fake.
package runner

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Result struct {
	Stdout   []byte
	ExitCode int
}

type Runner interface {
	// Run waits for the command. A non-zero exit is NOT an error: it is reported in
	// Result.ExitCode with err == nil. err is non-nil only when the command cannot
	// start or ctx is cancelled / times out.
	Run(ctx context.Context, name string, args ...string) (Result, error)
	// RunStdin is Run with bytes written to the command's stdin.
	RunStdin(ctx context.Context, stdin []byte, name string, args ...string) (Result, error)
	// Stream starts the command and returns its stdout. Cancelling ctx or closing the
	// reader kills the process and reaps it.
	Stream(ctx context.Context, name string, args ...string) (io.ReadCloser, error)
}

// Key joins name and args with single spaces. Fake uses it to look up responses.
func Key(name string, args ...string) string {
	return strings.Join(append([]string{name}, args...), " ")
}

// waitDelay bounds how long Wait lingers on I/O after the process is killed.
const waitDelay = time.Second

// Exec is the real Runner, backed by os/exec.
type Exec struct{}

func (Exec) Run(ctx context.Context, name string, args ...string) (Result, error) {
	return run(ctx, nil, name, args)
}

func (Exec) RunStdin(ctx context.Context, stdin []byte, name string, args ...string) (Result, error) {
	return run(ctx, stdin, name, args)
}

func run(ctx context.Context, stdin []byte, name string, args []string) (Result, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = waitDelay
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return Result{}, ctxErr
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return Result{Stdout: out.Bytes(), ExitCode: ee.ExitCode()}, nil
	}
	if err != nil {
		return Result{}, err
	}
	return Result{Stdout: out.Bytes()}, nil
}

func (Exec) Stream(ctx context.Context, name string, args ...string) (io.ReadCloser, error) {
	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, name, args...)
	// Own process group, so killing it also takes down children that hold the pipe open.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = waitDelay
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	s := &stream{r: stdout, cmd: cmd, ctx: ctx, cancel: cancel}
	go func() {
		<-ctx.Done()
		s.Close()
	}()
	return s, nil
}

// exitGrace is how long Close waits for a child that closed its stdout to exit on its
// own before it kills it.
const exitGrace = 100 * time.Millisecond

type stream struct {
	r      io.Reader
	cmd    *exec.Cmd
	ctx    context.Context
	cancel context.CancelFunc
	once   sync.Once
	err    error
}

func (s *stream) Read(p []byte) (int, error) { return s.r.Read(p) }

// Close reaps the process, killing its process group if it is still running. It is
// safe to call more than once, and returns the same result each time. The result is
// the child's exit error when it ended on its own (for example `exit status 1`), and
// nil when it ended because we cancelled or closed it.
func (s *stream) Close() error {
	s.once.Do(func() {
		if s.ctx.Err() != nil { // cancelled by the caller: the kill is ours
			s.cancel()
			_ = s.cmd.Wait()
			return
		}
		done := make(chan error, 1)
		go func() { done <- s.cmd.Wait() }()
		select {
		case err := <-done:
			s.cancel()
			s.err = selfExit(err)
		case <-time.After(exitGrace): // still running: closing it is what ends it
			s.cancel()
			<-done
		}
	})
	return s.err
}

// selfExit keeps the error of a process that exited on its own and drops the
// bookkeeping errors of a clean one.
func selfExit(err error) error {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return err
	}
	return nil // nil, or exec.ErrWaitDelay after a clean exit
}
