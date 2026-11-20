// Package auth implements the credential store, the prompt broker used for
// interactive authentication, and the construction of SSH auth methods.
//
// Secrets only live in memory: they are stored inside the encrypted vault and
// are never logged or written to disk by this package.
package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Kind identifies the type of an interactive prompt.
type Kind string

const (
	// KindPassword asks for a login password.
	KindPassword Kind = "password"
	// KindPassphrase asks for a private key passphrase.
	KindPassphrase Kind = "passphrase"
	// KindKeyboardInteractive asks the questions from an SSH
	// keyboard-interactive round.
	KindKeyboardInteractive Kind = "keyboard-interactive"
	// KindHostKey asks the user to trust a new host key.
	KindHostKey Kind = "host-key"
	// KindHostKeyChanged asks the user to accept a changed host key.
	KindHostKeyChanged Kind = "host-key-changed"
	// KindConfirm asks for confirmation of a dangerous operation.
	KindConfirm Kind = "confirm"
)

// Prompt is one question displayed to the user.
type Prompt struct {
	// Text is the question. It must not contain secrets.
	Text string `json:"text"`
	// Echo reports whether typed input may be displayed. Passwords and OTPs
	// must use false.
	Echo bool `json:"echo"`
}

// Request is a single interactive authentication request.
type Request struct {
	// ID is the unique request identifier. An ID is generated when empty.
	ID string `json:"id"`
	// Kind selects the dialog type.
	Kind Kind `json:"kind"`
	// Host is the "host:port" the request belongs to, when applicable.
	Host string `json:"host,omitempty"`
	// Title is a short dialog title.
	Title string `json:"title,omitempty"`
	// Message is the optional descriptive text.
	Message string `json:"message,omitempty"`
	// Prompts are the questions to answer. Password and passphrase requests
	// normally carry exactly one hidden prompt.
	Prompts []Prompt `json:"prompts,omitempty"`
	// AllowRemember asks the UI to offer storing the answer, when supported.
	AllowRemember bool `json:"allow_remember,omitempty"`
	// Timeout overrides the broker default for this request.
	Timeout time.Duration `json:"timeout_ns,omitempty"`
}

// Response is the user's answer to a Request.
type Response struct {
	// Answers correspond one-to-one with Request.Prompts.
	Answers []string `json:"answers,omitempty"`
	// Accepted is set by confirmation dialogs.
	Accepted bool `json:"accepted"`
	// Remember reports that the user asked to persist the answer.
	Remember bool `json:"remember,omitempty"`
}

// EventType classifies broker events published to the UI.
type EventType string

const (
	// EventRequest means the request became the active dialog.
	EventRequest EventType = "prompt.request"
	// EventResolved means the request was answered.
	EventResolved EventType = "prompt.resolved"
	// EventCancelled means the request timed out, was cancelled, or was
	// dropped because the broker closed.
	EventCancelled EventType = "prompt.cancelled"
)

// Event is published whenever broker state changes.
type Event struct {
	Type     EventType `json:"type"`
	Request  Request   `json:"request"`
	Response *Response `json:"response,omitempty"`
	// Reason is "answered", "cancelled", "timeout", or "closed".
	Reason string `json:"reason,omitempty"`
}

// Publisher receives broker events. It must not block: the broker calls it
// synchronously and a slow publisher delays other prompts.
type Publisher func(Event)

// BrokerOptions configures a Broker.
type BrokerOptions struct {
	// MaxPending bounds the queue, including the active request. Defaults to
	// 64.
	MaxPending int
	// Timeout is the default per-request timeout. Defaults to 5 minutes.
	Timeout time.Duration
	// NewID generates request identifiers. Defaults to 128 random bits.
	NewID func() (string, error)
	// Publisher receives state changes. It may be nil.
	Publisher Publisher
}

const (
	defaultMaxPending = 64
	defaultTimeout    = 5 * time.Minute

	maxPromptCount = 32
	maxAnswerCount = 32
	maxAnswerLen   = 64 << 10
	maxPromptLen   = 4096
	maxMessageLen  = 8192
	maxTitleLen    = 256
	maxHostLen     = 512
	maxRequestID   = 128
)

var (
	// ErrClosed means the broker no longer accepts requests.
	ErrClosed = errors.New("auth: prompt broker closed")
	// ErrQueueFull means too many requests are already pending.
	ErrQueueFull = errors.New("auth: prompt queue full")
	// ErrRequestNotFound means the request ID is unknown or already resolved.
	ErrRequestNotFound = errors.New("auth: prompt request not found")
	// ErrDuplicateRequest means the request ID is already in use.
	ErrDuplicateRequest = errors.New("auth: duplicate prompt request")
	// ErrInvalidRequest means a request field failed validation.
	ErrInvalidRequest = errors.New("auth: invalid prompt request")
	// ErrInvalidResponse means the answer does not match the request.
	ErrInvalidResponse = errors.New("auth: invalid prompt response")
	// ErrTimeout means no answer arrived before the request timeout.
	ErrTimeout = errors.New("auth: prompt timed out")
)

type pending struct {
	req  Request
	done chan result
}

type result struct {
	resp Response
	err  error
}

// Broker serializes interactive prompts. Only the head of the queue is
// active; the UI shows one dialog at a time.
type Broker struct {
	mu      sync.Mutex
	queue   []*pending
	byID    map[string]*pending
	closed  bool
	closeCh chan struct{}

	max       int
	timeout   time.Duration
	newID     func() (string, error)
	publisher Publisher
}

// NewBroker creates a prompt broker.
func NewBroker(opts BrokerOptions) (*Broker, error) {
	if opts.MaxPending == 0 {
		opts.MaxPending = defaultMaxPending
	}
	if opts.MaxPending < 0 {
		return nil, fmt.Errorf("%w: max pending must be positive", ErrInvalidRequest)
	}
	if opts.MaxPending > 1024 {
		return nil, fmt.Errorf("%w: max pending %d exceeds 1024", ErrInvalidRequest, opts.MaxPending)
	}
	if opts.Timeout == 0 {
		opts.Timeout = defaultTimeout
	}
	if opts.Timeout < 0 {
		return nil, fmt.Errorf("%w: timeout must be positive", ErrInvalidRequest)
	}
	if opts.NewID == nil {
		opts.NewID = newRequestID
	}

	return &Broker{
		byID:      make(map[string]*pending, opts.MaxPending),
		closeCh:   make(chan struct{}),
		max:       opts.MaxPending,
		timeout:   opts.Timeout,
		newID:     opts.NewID,
		publisher: opts.Publisher,
	}, nil
}

func newRequestID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("auth: generate request id: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

// Ask enqueues req and blocks until it is answered, ctx is cancelled, the
// request times out, or the broker closes.
func (b *Broker) Ask(ctx context.Context, req Request) (Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := validateRequest(&req); err != nil {
		return Response{}, err
	}
	if req.ID == "" {
		id, err := b.newID()
		if err != nil {
			return Response{}, err
		}
		req.ID = id
	}

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = b.timeout
	}

	p := &pending{req: req, done: make(chan result, 1)}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return Response{}, ErrClosed
	}
	if _, exists := b.byID[req.ID]; exists {
		b.mu.Unlock()
		return Response{}, ErrDuplicateRequest
	}
	if len(b.queue) >= b.max {
		b.mu.Unlock()
		return Response{}, ErrQueueFull
	}
	activated := len(b.queue) == 0
	b.queue = append(b.queue, p)
	b.byID[req.ID] = p
	b.mu.Unlock()

	if activated {
		b.publish(Event{Type: EventRequest, Request: req})
	}

	var timer *time.Timer
	var timeoutCh <-chan time.Time
	if timeout > 0 {
		timer = time.NewTimer(timeout)
		defer timer.Stop()
		timeoutCh = timer.C
	}

	select {
	case res := <-p.done:
		return res.resp, res.err
	case <-ctx.Done():
		b.remove(p, "cancelled", ctx.Err())
		return Response{}, ctx.Err()
	case <-timeoutCh:
		b.remove(p, "timeout", ErrTimeout)
		return Response{}, ErrTimeout
	case <-b.closeCh:
		return Response{}, ErrClosed
	}
}

// Respond resolves an active or queued request. It is safe to call with an
// unknown ID; ErrRequestNotFound is returned.
func (b *Broker) Respond(id string, resp Response) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return ErrRequestNotFound
	}

	b.mu.Lock()
	p, ok := b.byID[id]
	if !ok {
		b.mu.Unlock()
		return ErrRequestNotFound
	}
	if err := validateResponse(p.req, &resp); err != nil {
		b.mu.Unlock()
		return err
	}
	next, removed := b.removeLocked(id)
	if removed {
		p.done <- result{resp: resp}
	}
	b.mu.Unlock()

	if !removed {
		return ErrRequestNotFound
	}
	b.publish(Event{Type: EventResolved, Request: p.req, Response: &resp, Reason: "answered"})
	if next != nil {
		b.publish(Event{Type: EventRequest, Request: next.req})
	}

	return nil
}

// Cancel drops a pending request and wakes its Ask caller with ErrCancelled.
func (b *Broker) Cancel(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return ErrRequestNotFound
	}

	b.mu.Lock()
	p, ok := b.byID[id]
	if !ok {
		b.mu.Unlock()
		return ErrRequestNotFound
	}
	next, removed := b.removeLocked(id)
	if removed {
		p.done <- result{err: ErrCancelled}
	}
	b.mu.Unlock()

	if !removed {
		return ErrRequestNotFound
	}
	b.publish(Event{Type: EventCancelled, Request: p.req, Reason: "cancelled"})
	if next != nil {
		b.publish(Event{Type: EventRequest, Request: next.req})
	}

	return nil
}

// Pending returns a copy of the queue, active request first.
func (b *Broker) Pending() []Request {
	b.mu.Lock()
	defer b.mu.Unlock()

	out := make([]Request, len(b.queue))
	for i, p := range b.queue {
		out[i] = cloneRequest(p.req)
	}
	return out
}

// Active returns the currently displayed request.
func (b *Broker) Active() (Request, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if len(b.queue) == 0 {
		return Request{}, false
	}
	return cloneRequest(b.queue[0].req), true
}

// Close rejects new requests and wakes every waiting caller with ErrClosed.
func (b *Broker) Close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	close(b.closeCh)

	queued := b.queue
	b.queue = nil
	b.byID = make(map[string]*pending)
	for _, p := range queued {
		p.done <- result{err: ErrClosed}
	}
	b.mu.Unlock()

	for _, p := range queued {
		b.publish(Event{Type: EventCancelled, Request: p.req, Reason: "closed"})
	}
}

// ErrCancelled means the request was cancelled by the user or the caller.
var ErrCancelled = errors.New("auth: prompt cancelled")

// remove cancels p and publishes the state change.
func (b *Broker) remove(p *pending, reason string, cause error) {
	b.mu.Lock()
	next, removed := b.removeLocked(p.req.ID)
	if removed {
		p.done <- result{err: cause}
	}
	b.mu.Unlock()

	if !removed {
		return
	}
	b.publish(Event{Type: EventCancelled, Request: p.req, Reason: reason})
	if next != nil {
		b.publish(Event{Type: EventRequest, Request: next.req})
	}
}

// removeLocked deletes id from the queue and returns the new head, if any.
func (b *Broker) removeLocked(id string) (*pending, bool) {
	index := -1
	for i, p := range b.queue {
		if p.req.ID == id {
			index = i
			break
		}
	}
	if index < 0 {
		return nil, false
	}

	delete(b.byID, id)
	b.queue = append(b.queue[:index], b.queue[index+1:]...)
	if index == 0 && len(b.queue) > 0 {
		return b.queue[0], true
	}
	return nil, true
}

func (b *Broker) publish(event Event) {
	if b.publisher == nil {
		return
	}
	b.publisher(event)
}

// String redacts answers so accidental logging cannot leak OTPs or passwords.
func (r Response) String() string {
	return fmt.Sprintf("Response{Answers:%d Accepted:%v Remember:%v}", len(r.Answers), r.Accepted, r.Remember)
}

func validateRequest(req *Request) error {
	switch req.Kind {
	case KindPassword, KindPassphrase, KindKeyboardInteractive,
		KindHostKey, KindHostKeyChanged, KindConfirm:
	default:
		return fmt.Errorf("%w: unknown kind %q", ErrInvalidRequest, req.Kind)
	}
	req.ID = strings.TrimSpace(req.ID)
	for _, r := range req.ID {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return fmt.Errorf("%w: id must not contain whitespace or control characters", ErrInvalidRequest)
		}
	}
	if len(req.ID) > maxRequestID {
		return fmt.Errorf("%w: id is longer than %d bytes", ErrInvalidRequest, maxRequestID)
	}
	if len(req.Host) > maxHostLen {
		return fmt.Errorf("%w: host is longer than %d bytes", ErrInvalidRequest, maxHostLen)
	}
	if len(req.Title) > maxTitleLen {
		return fmt.Errorf("%w: title is longer than %d bytes", ErrInvalidRequest, maxTitleLen)
	}
	if len(req.Message) > maxMessageLen {
		return fmt.Errorf("%w: message is longer than %d bytes", ErrInvalidRequest, maxMessageLen)
	}
	if len(req.Prompts) > maxPromptCount {
		return fmt.Errorf("%w: too many prompts: %d", ErrInvalidRequest, len(req.Prompts))
	}
	for i, prompt := range req.Prompts {
		if len(prompt.Text) > maxPromptLen {
			return fmt.Errorf("%w: prompt %d is too long", ErrInvalidRequest, i)
		}
	}
	if req.Timeout < 0 {
		return fmt.Errorf("%w: timeout must not be negative", ErrInvalidRequest)
	}

	// Requests that need typed input must carry prompts; confirmations must
	// not, otherwise the UI cannot decide which controls to render.
	switch req.Kind {
	case KindPassword, KindPassphrase:
		if len(req.Prompts) != 1 {
			return fmt.Errorf("%w: %s requires exactly one prompt", ErrInvalidRequest, req.Kind)
		}
	case KindKeyboardInteractive:
		if len(req.Prompts) == 0 {
			return fmt.Errorf("%w: keyboard-interactive requires prompts", ErrInvalidRequest)
		}
	case KindHostKey, KindHostKeyChanged, KindConfirm:
		if len(req.Prompts) != 0 {
			return fmt.Errorf("%w: %s must not carry prompts", ErrInvalidRequest, req.Kind)
		}
	}

	return nil
}

func validateResponse(req Request, resp *Response) error {
	if len(resp.Answers) != len(req.Prompts) {
		return fmt.Errorf("%w: got %d answers for %d prompts",
			ErrInvalidResponse, len(resp.Answers), len(req.Prompts))
	}
	if len(resp.Answers) > maxAnswerCount {
		return fmt.Errorf("%w: too many answers", ErrInvalidResponse)
	}
	for i, answer := range resp.Answers {
		if len(answer) > maxAnswerLen {
			return fmt.Errorf("%w: answer %d is too long", ErrInvalidResponse, i)
		}
	}

	return nil
}

func cloneRequest(req Request) Request {
	if req.Prompts != nil {
		req.Prompts = append([]Prompt(nil), req.Prompts...)
	}
	return req
}
