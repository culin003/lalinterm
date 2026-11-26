// Package anthropic implements the Anthropic Messages streaming provider.
package anthropic

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cooper/lalinterm/internal/ai"
	"github.com/cooper/lalinterm/internal/audit"
)

const (
	apiVersion     = "2023-06-01"
	maxLineBytes   = 1 << 20
	maxResultBytes = 1 << 20
	maxErrorBytes  = 4 << 10
	maxAttempts    = 2
	retryDelay     = 50 * time.Millisecond
)

// Client streams messages from the Anthropic API.
type Client struct {
	profile ai.Profile
	client  *http.Client
}

// New creates a client for profile.
func New(profile ai.Profile) (*Client, error) {
	if profile.Kind != ai.ProviderAnthropic {
		return nil, fmt.Errorf("%w: anthropic provider requires anthropic kind", ai.ErrInvalidConfig)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if profile.Proxy != "" {
		proxy, err := url.Parse(profile.Proxy)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid proxy: %w", ai.ErrInvalidConfig, err)
		}
		transport.Proxy = http.ProxyURL(proxy)
	}
	return &Client{
		profile: profile,
		client:  &http.Client{Transport: transport, Timeout: time.Duration(profile.TimeoutSec) * time.Second},
	}, nil
}

type contentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   string          `json:"content,omitempty"`
}

type outgoingMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type chatRequest struct {
	Model       string            `json:"model"`
	Messages    []outgoingMessage `json:"messages"`
	System      string            `json:"system,omitempty"`
	Stream      bool              `json:"stream"`
	MaxTokens   int               `json:"max_tokens"`
	Temperature float64           `json:"temperature,omitempty"`
}

func convertMessages(messages []ai.Message) []outgoingMessage {
	out := make([]outgoingMessage, 0, len(messages))
	for _, msg := range messages {
		role := msg.Role
		if role != "assistant" {
			role = "user"
		}
		switch {
		case msg.Role == "tool":
			out = append(out, outgoingMessage{Role: "user", Content: []contentBlock{{
				Type: "tool_result", ToolUseID: msg.ToolCallID, Content: msg.Content,
			}}})
		case msg.Role == "assistant" && len(msg.ToolCalls) > 0:
			blocks := make([]contentBlock, 0, len(msg.ToolCalls)+1)
			if msg.Content != "" {
				blocks = append(blocks, contentBlock{Type: "text", Text: msg.Content})
			}
			for _, call := range msg.ToolCalls {
				input := call.Input
				if len(input) == 0 {
					input = json.RawMessage(`{}`)
				}
				blocks = append(blocks, contentBlock{
					Type: "tool_use", ID: call.ID, Name: call.Name, Input: input,
				})
			}
			out = append(out, outgoingMessage{Role: role, Content: blocks})
		default:
			out = append(out, outgoingMessage{Role: role, Content: msg.Content})
		}
	}
	return out
}

type streamEvent struct {
	Type         string `json:"type"`
	Index        int    `json:"index"`
	ContentBlock struct {
		Type  string          `json:"type"`
		ID    string          `json:"id"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	} `json:"content_block"`
	Delta struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		PartialJSON string `json:"partial_json"`
	} `json:"delta"`
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
}

type pendingTool struct {
	call      ai.ToolCall
	arguments strings.Builder
}

// Stream implements ai.Provider.
func (c *Client) Stream(
	ctx context.Context, req ai.Request, emit func(ai.Delta) error,
) (ai.Result, error) {
	body, err := json.Marshal(c.buildRequest(req))
	if err != nil {
		return ai.Result{}, err
	}
	response, err := c.do(ctx, body)
	if err != nil {
		return ai.Result{}, err
	}
	defer func() { _ = response.Body.Close() }()

	var result ai.Result
	var total int
	pending := make(map[int]*pendingTool)
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 64<<10), maxLineBytes)
	eventType := ""

	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		switch {
		case bytes.HasPrefix(line, []byte("event:")):
			eventType = string(bytes.TrimSpace(bytes.TrimPrefix(line, []byte("event:"))))
			continue
		case !bytes.HasPrefix(line, []byte("data:")):
			continue
		}
		data := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
		if eventType == "" {
			eventType = "message"
		}
		var event streamEvent
		if err := json.Unmarshal(data, &event); err != nil {
			return result, fmt.Errorf("anthropic: invalid stream event: %w", err)
		}
		if eventType == "error" || event.Type == "error" {
			return result, errors.New(audit.Redact(event.Error.Message))
		}

		delta := ai.Delta{}
		switch {
		case event.Type == "content_block_delta" && event.Delta.Type == "text_delta":
			text := event.Delta.Text
			if total+len(text) > maxResultBytes {
				return result, fmt.Errorf("%w: response too large", ai.ErrLimit)
			}
			total += len(text)
			result.Text += text
			delta.Text = text
		case event.Type == "content_block_start" && event.ContentBlock.Type == "tool_use":
			pending[event.Index] = &pendingTool{call: ai.ToolCall{
				ID:    event.ContentBlock.ID,
				Name:  event.ContentBlock.Name,
				Input: event.ContentBlock.Input,
			}}
		case event.Type == "content_block_delta" && event.Delta.Type == "input_json_delta":
			if entry, ok := pending[event.Index]; ok {
				entry.arguments.WriteString(event.Delta.PartialJSON)
			}
		case event.Type == "message_stop":
			result.Finish = "stop"
		}
		if err := emit(delta); err != nil {
			return result, err
		}
		eventType = ""
	}
	if err := scanner.Err(); err != nil {
		return result, err
	}

	for index := 0; index < len(pending); index++ {
		entry, ok := pending[index]
		if !ok {
			continue
		}
		if entry.arguments.Len() > 0 {
			entry.call.Input = json.RawMessage(entry.arguments.String())
		}
		result.ToolCalls = append(result.ToolCalls, entry.call)
	}
	return result, nil
}

func (c *Client) buildRequest(req ai.Request) chatRequest {
	out := chatRequest{
		Model:       req.Model,
		Stream:      true,
		MaxTokens:   req.MaxTokens,
		Temperature: req.Temperature,
		Messages:    make([]outgoingMessage, 0, len(req.Messages)),
	}
	for _, msg := range req.Messages {
		if msg.Role == "system" {
			if out.System == "" {
				out.System = msg.Content
			}
			continue
		}
		out.Messages = append(out.Messages, convertMessages([]ai.Message{msg})...)
	}
	if out.Model == "" {
		out.Model = c.profile.Model
	}
	if out.MaxTokens == 0 {
		out.MaxTokens = c.profile.MaxTokens
	}
	return out
}

func (c *Client) do(ctx context.Context, body []byte) (*http.Response, error) {
	endpoint := strings.TrimRight(c.profile.BaseURL, "/")
	switch {
	case strings.HasSuffix(endpoint, "/v1/messages"):
	case strings.HasSuffix(endpoint, "/v1"):
		endpoint += "/messages"
	default:
		endpoint += "/v1/messages"
	}

	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("x-api-key", c.profile.APIKey)
		request.Header.Set("anthropic-version", apiVersion)
		for key, value := range c.profile.Headers {
			request.Header.Set(key, value)
		}

		response, err := c.client.Do(request)
		if err != nil {
			return nil, err
		}
		if response.StatusCode == http.StatusOK {
			return response, nil
		}
		retryable := response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500
		lastErr = readStatusError(response)
		_ = response.Body.Close()
		if !retryable || attempt+1 >= maxAttempts {
			return nil, lastErr
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(retryDelay):
		}
	}
	if lastErr == nil {
		lastErr = errors.New("anthropic: request failed")
	}
	return nil, lastErr
}

func readStatusError(response *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBytes))
	message := strings.TrimSpace(string(data))
	if len(message) > 512 {
		message = message[:512]
	}
	return fmt.Errorf("anthropic: status %d: %s", response.StatusCode, audit.Redact(message))
}
