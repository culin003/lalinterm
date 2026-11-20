package broadcast

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/cooper/lalinterm/internal/policy"
)

type fakeSession struct {
	stdout io.Writer
	stderr io.Writer
	runErr error
	delay  time.Duration
	pty    bool
	closed bool
}

func (s *fakeSession) SetOutput(stdout, stderr io.Writer) {
	s.stdout, s.stderr = stdout, stderr
}

func (s *fakeSession) Run(string) error {
	if s.delay > 0 {
		time.Sleep(s.delay)
	}
	_, _ = s.stdout.Write([]byte("out"))
	_, _ = s.stderr.Write([]byte("err"))
	return s.runErr
}

func (s *fakeSession) Close() error {
	s.closed = true
	return nil
}

func (s *fakeSession) RequestPty(string, int, int, ssh.TerminalModes) error {
	s.pty = true
	return nil
}

type fakeExecutor struct {
	sessions []*fakeSession
	calls    atomic.Int32
}

func (e *fakeExecutor) NewSession() (CommandSession, error) {
	index := int(e.calls.Add(1)) - 1
	if index < 0 || index >= len(e.sessions) {
		return nil, errors.New("no more sessions")
	}
	return e.sessions[index], nil
}

func TestRunCommands(t *testing.T) {
	t.Parallel()

	targets := []Target{
		{ID: "a", HostID: "h1", Executor: &fakeExecutor{sessions: []*fakeSession{{}}}},
		{ID: "b", HostID: "h2", Executor: &fakeExecutor{sessions: []*fakeSession{{runErr: NewExitError(7)}}}},
		{ID: "c", HostID: "h3", Protected: true, Executor: &fakeExecutor{sessions: []*fakeSession{{}}}},
	}

	results := RunCommands(context.Background(), targets, "echo hi", CommandOptions{})
	if len(results) != 3 {
		t.Fatalf("results = %+v", results)
	}
	if results[0].Stdout != "out" || results[0].Stderr != "err" || results[0].ExitCode != 0 {
		t.Fatalf("result a = %+v", results[0])
	}
	if results[1].ExitCode != 7 {
		t.Fatalf("result b = %+v", results[1])
	}
	if !results[2].Skipped || results[2].Error != "protected host" {
		t.Fatalf("result c = %+v", results[2])
	}
	if results[0].Duration <= 0 {
		t.Fatal("duration was not recorded")
	}
}

func TestRunCommands_LimitsAndFailureOnly(t *testing.T) {
	t.Parallel()

	session := &fakeSession{runErr: errors.New("boom")}
	targets := []Target{{ID: "a", Executor: &fakeExecutor{sessions: []*fakeSession{session}}}}
	results := RunCommands(context.Background(), targets, "echo x", CommandOptions{MaxOutput: 2})
	if !results[0].Truncated || results[0].Stdout != "ou" || results[0].Stderr != "er" {
		t.Fatalf("limited result = %+v", results[0])
	}
	if results[0].Error != "boom" {
		t.Fatalf("error = %q", results[0].Error)
	}
	if only := RunCommands(context.Background(), targets, "echo x", CommandOptions{FailureOnly: true}); len(only) != 1 {
		t.Fatalf("failure-only results = %+v", only)
	}

	empty := []Target{{ID: "empty", Executor: &fakeExecutor{}}}
	if result := RunCommands(context.Background(), empty, "x", CommandOptions{}); result[0].Error == "" {
		t.Fatal("missing session error not recorded")
	}
	if result := RunCommands(context.Background(), []Target{{ID: "nil"}}, "x", CommandOptions{}); result[0].Error == "" {
		t.Fatal("nil executor error not recorded")
	}
	if result := RunCommands(context.Background(), []Target{{ID: "empty", Executor: &fakeExecutor{sessions: []*fakeSession{{}}}}}, "  ", CommandOptions{}); result[0].Error == "" {
		t.Fatal("empty command error not recorded")
	}
}

func TestRunCommands_TimeoutAndCancel(t *testing.T) {
	t.Parallel()

	targets := func(delay time.Duration) []Target {
		return []Target{{ID: "slow", Executor: &fakeExecutor{sessions: []*fakeSession{{delay: delay}}}}}
	}

	results := RunCommands(context.Background(), targets(100*time.Millisecond), "sleep", CommandOptions{Timeout: 5 * time.Millisecond})
	if !strings.Contains(results[0].Error, "deadline exceeded") {
		t.Fatalf("timeout result = %+v", results[0])
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	results = RunCommands(ctx, targets(time.Millisecond), "x", CommandOptions{})
	if len(results) != 1 || !results[0].Skipped || results[0].Error != "cancelled" {
		t.Fatalf("cancelled results = %+v", results)
	}
}

func TestRunCommands_PTY(t *testing.T) {
	t.Parallel()

	session := &fakeSession{}
	targets := []Target{{ID: "pty", Executor: &fakeExecutor{sessions: []*fakeSession{session}}}}
	results := RunCommands(context.Background(), targets, "vim", CommandOptions{PTY: true})
	if !session.pty || results[0].Error != "" {
		t.Fatalf("PTY result = %+v, pty=%v", results[0], session.pty)
	}
	_ = session
}

func TestRunCommands_ConcurrencyCap(t *testing.T) {
	t.Parallel()

	var active atomic.Int32
	var peak atomic.Int32
	executor := executorFunc(func() (CommandSession, error) {
		current := active.Add(1)
		for {
			old := peak.Load()
			if current <= old || peak.CompareAndSwap(old, current) {
				break
			}
		}
		return &countingSession{active: &active}, nil
	})

	targets := make([]Target, 9)
	for i := range targets {
		targets[i] = Target{ID: string(rune('a' + i)), Executor: executor}
	}
	results := RunCommands(context.Background(), targets, "x", CommandOptions{Concurrency: 2})
	if len(results) != 9 || peak.Load() > 2 {
		t.Fatalf("peak concurrency = %d", peak.Load())
	}
}

type executorFunc func() (CommandSession, error)

func (f executorFunc) NewSession() (CommandSession, error) { return f() }

type countingSession struct {
	active *atomic.Int32
}

func (s *countingSession) SetOutput(io.Writer, io.Writer) {}
func (s *countingSession) Run(string) error {
	time.Sleep(time.Millisecond)
	s.active.Add(-1)
	return nil
}
func (s *countingSession) Close() error { return nil }

func TestExportAndSort(t *testing.T) {
	t.Parallel()

	results := []Result{
		{TargetID: "b", HostID: "h2", ExitCode: 1, Error: "boom"},
		{TargetID: "a", HostID: "h1"},
	}
	SortResults(results)
	if results[0].TargetID != "a" {
		t.Fatalf("sorted = %+v", results)
	}

	jsonData, err := Export(results, "json")
	if err != nil {
		t.Fatalf("Export(json) error = %v", err)
	}
	var decoded []Result
	if err := json.Unmarshal(jsonData, &decoded); err != nil || len(decoded) != 2 {
		t.Fatalf("json decode error = %v", err)
	}

	csvData, err := Export(results, "CSV")
	if err != nil {
		t.Fatalf("Export(csv) error = %v", err)
	}
	rows, err := csv.NewReader(strings.NewReader(string(csvData))).ReadAll()
	if err != nil || len(rows) != 3 {
		t.Fatalf("csv decode error = %v", err)
	}
	if _, err := Export(results, "xml"); err == nil {
		t.Fatal("Export(xml) error = nil")
	}
}

func TestRunOne_PolicyAndPTYUnsupported(t *testing.T) {
	t.Parallel()

	permissive := mustPolicy(t, policy.Options{BroadcastProtected: false})
	result := RunCommands(context.Background(), []Target{{ID: "p", Protected: true, Executor: &fakeExecutor{sessions: []*fakeSession{{}}}}}, "x", CommandOptions{Policy: permissive})
	if result[0].Skipped {
		t.Fatal("permissive policy skipped a protected host")
	}

	session := &noPTYSession{}
	result = RunCommands(context.Background(), []Target{{ID: "n", Executor: executorFunc(func() (CommandSession, error) { return session, nil })}}, "x", CommandOptions{PTY: true})
	if result[0].Error != "PTY unsupported" {
		t.Fatalf("PTY error = %q", result[0].Error)
	}
}

type noPTYSession struct{}

func (*noPTYSession) SetOutput(io.Writer, io.Writer) {}
func (*noPTYSession) Run(string) error               { return nil }
func (*noPTYSession) Close() error                   { return nil }
