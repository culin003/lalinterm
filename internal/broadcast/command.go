package broadcast

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/cooper/lalinterm/internal/policy"
	"github.com/cooper/lalinterm/internal/safego"
)

// CommandSession is the subset of *ssh.Session needed for one-shot commands.
type CommandSession interface {
	SetOutput(stdout, stderr io.Writer)
	Run(command string) error
	Close() error
}

// PTYSession is implemented by sessions that can request a terminal.
type PTYSession interface {
	RequestPty(term string, height, width int, modes ssh.TerminalModes) error
}

// Executor opens command sessions for one target.
type Executor interface {
	NewSession() (CommandSession, error)
}

// Target is one host taking part in a one-shot command run.
type Target struct {
	ID        string
	HostID    string
	Protected bool
	Executor  Executor
}

// CommandOptions configures a one-shot command run.
type CommandOptions struct {
	Concurrency int
	Timeout     time.Duration
	MaxOutput   int
	PTY         bool
	FailureOnly bool
	Policy      *policy.Set
}

// Result captures one target's command outcome.
type Result struct {
	TargetID  string        `json:"target_id"`
	HostID    string        `json:"host_id"`
	Stdout    string        `json:"stdout"`
	Stderr    string        `json:"stderr"`
	ExitCode  int           `json:"exit_code"`
	Duration  time.Duration `json:"duration_ns"`
	Error     string        `json:"error,omitempty"`
	Truncated bool          `json:"truncated,omitempty"`
	Skipped   bool          `json:"skipped,omitempty"`
}

// RunCommands executes command on each target with bounded concurrency and
// output. Protected hosts are skipped by policy.
func RunCommands(ctx context.Context, targets []Target, command string, opts CommandOptions) []Result {
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.Concurrency == 0 {
		opts.Concurrency = defaultConcurrency
	}
	if opts.Concurrency < 1 || opts.Concurrency > maxConcurrency {
		opts.Concurrency = defaultConcurrency
	}
	if opts.Timeout <= 0 {
		opts.Timeout = defaultTimeout
	}
	if opts.MaxOutput <= 0 {
		opts.MaxOutput = defaultMaxOutput
	}
	if opts.Policy == nil {
		opts.Policy = policy.Default()
	}

	results := make([]Result, len(targets))
	jobs := make(chan int)
	var wg sync.WaitGroup

	for i := 0; i < min(opts.Concurrency, len(targets)); i++ {
		wg.Add(1)
		safego.Go("broadcast.worker", func() {
			defer wg.Done()
			for index := range jobs {
				results[index] = runOne(ctx, targets[index], command, opts)
			}
		})
	}

	for i := range targets {
		select {
		case jobs <- i:
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			for j := i; j < len(targets); j++ {
				results[j] = Result{TargetID: targets[j].ID, HostID: targets[j].HostID, Skipped: true, Error: "cancelled"}
			}
			return filterResults(results, opts.FailureOnly)
		}
	}
	close(jobs)
	wg.Wait()

	return filterResults(results, opts.FailureOnly)
}

func runOne(ctx context.Context, target Target, command string, opts CommandOptions) Result {
	result := Result{TargetID: target.ID, HostID: target.HostID}
	if err := ctx.Err(); err != nil {
		result.Skipped = true
		result.Error = err.Error()
		return result
	}
	if !opts.Policy.CanBroadcast(target.Protected) {
		result.Skipped = true
		result.Error = "protected host"
		return result
	}
	if target.Executor == nil {
		result.Error = "nil executor"
		return result
	}
	if strings.TrimSpace(command) == "" {
		result.Error = "empty command"
		return result
	}

	session, err := target.Executor.NewSession()
	if err != nil {
		result.Error = err.Error()
		return result
	}
	defer func() { _ = session.Close() }()

	if opts.PTY {
		if pty, ok := session.(PTYSession); ok {
			if err := pty.RequestPty("xterm-256color", 24, 80, nil); err != nil {
				result.Error = err.Error()
				return result
			}
		} else {
			result.Error = "PTY unsupported"
			return result
		}
	}

	stdout := &limitedWriter{limit: opts.MaxOutput}
	stderr := &limitedWriter{limit: opts.MaxOutput}
	session.SetOutput(stdout, stderr)

	runCtx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()

	started := time.Now()
	done := make(chan error, 1)
	safego.Go("broadcast.runCommand", func() { done <- session.Run(command) })

	select {
	case err := <-done:
		result.Duration = time.Since(started)
		result.Stdout = stdout.String()
		result.Stderr = stderr.String()
		result.Truncated = stdout.Truncated() || stderr.Truncated()
		if err != nil {
			var exit *exitError
			if errors.As(err, &exit) {
				result.ExitCode = exit.code
			} else {
				result.Error = err.Error()
			}
		}
	case <-runCtx.Done():
		result.Duration = time.Since(started)
		result.Stdout = stdout.String()
		result.Stderr = stderr.String()
		// Run may still be writing on its own goroutine, so the flag has to
		// be read under the writer's lock.
		result.Truncated = stdout.Truncated() || stderr.Truncated()
		result.Error = runCtx.Err().Error()
		_ = session.Close()
	}

	return result
}

// exitError carries an SSH remote exit status.
type exitError struct {
	code int
}

func (e *exitError) Error() string {
	return fmt.Sprintf("remote command exited with status %d", e.code)
}

// NewExitError builds an error that RunCommands records as an exit code.
func NewExitError(code int) error {
	return &exitError{code: code}
}

type limitedWriter struct {
	mu        sync.Mutex
	buffer    strings.Builder
	limit     int
	truncated bool
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	remaining := w.limit - w.buffer.Len()
	if remaining <= 0 {
		w.truncated = true
		return len(p), nil
	}
	if len(p) > remaining {
		w.buffer.Write(p[:remaining])
		w.truncated = true
		return len(p), nil
	}
	w.buffer.Write(p)
	return len(p), nil
}

func (w *limitedWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buffer.String()
}

// Truncated reports whether output exceeded the limit. It is safe to call
// while a writer is still receiving data.
func (w *limitedWriter) Truncated() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.truncated
}

func filterResults(results []Result, failureOnly bool) []Result {
	if !failureOnly {
		return results
	}

	out := make([]Result, 0, len(results))
	for _, result := range results {
		if result.Error != "" || result.ExitCode != 0 || result.Skipped {
			out = append(out, result)
		}
	}
	return out
}

// Export renders results as CSV or JSON. It never includes raw commands, so
// it is safe to store alongside audit summaries.
func Export(results []Result, format string) ([]byte, error) {
	switch strings.ToLower(format) {
	case "json":
		return json.MarshalIndent(results, "", "  ")
	case "csv":
		var buf strings.Builder
		writer := csv.NewWriter(&buf)
		header := []string{"target_id", "host_id", "exit_code", "duration_ns", "error", "truncated", "skipped"}
		if err := writer.Write(header); err != nil {
			return nil, err
		}
		for _, result := range results {
			row := []string{
				result.TargetID,
				result.HostID,
				fmt.Sprint(result.ExitCode),
				fmt.Sprint(result.Duration),
				result.Error,
				fmt.Sprint(result.Truncated),
				fmt.Sprint(result.Skipped),
			}
			if err := writer.Write(row); err != nil {
				return nil, err
			}
		}
		writer.Flush()
		if err := writer.Error(); err != nil {
			return nil, err
		}
		return []byte(buf.String()), nil
	default:
		return nil, fmt.Errorf("broadcast: unknown export format %q", format)
	}
}

// SortResults orders results by target ID for stable exports.
func SortResults(results []Result) {
	sort.Slice(results, func(i, j int) bool { return results[i].TargetID < results[j].TargetID })
}

var (
	_ io.Writer = (*limitedWriter)(nil)
	_ error     = (*exitError)(nil)
)
