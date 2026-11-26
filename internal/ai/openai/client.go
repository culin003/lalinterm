// Package openai implements an OpenAI-compatible streaming provider.
// It covers OpenAI, DeepSeek, vLLM and Ollama's /v1 endpoint.
package openai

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
	maxLineBytes   = 1 << 20
	maxResultBytes = 1 << 20
	maxErrorBytes  = 4 << 10
	maxAttempts    = 2
	retryDelay     = 50 * time.Millisecond
)

// Client streams chat completions from an OpenAI-compatible endpoint.
type Client struct {
	profile ai.Profile
	client  *http.Client
}

// New creates a client for profile.
func New(profile ai.Profile) (*Client, error) {
	if profile.Kind != ai.ProviderOpenAI {
		return nil, fmt.Errorf("%w: openai provider requires openai_compatible kind", ai.ErrInvalidConfig)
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

type toolDefinition struct {
	Type     string       `json:"type"`
	Function functionSpec `json:"function"`
}

type functionSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
}

type outgoingToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type outgoingMessage struct {
	Role       string             `json:"role"`
	Content    string             `json:"content,omitempty"`
	ToolCallID string             `json:"tool_call_id,omitempty"`
	Name       string             `json:"name,omitempty"`
	ToolCalls  []outgoingToolCall `json:"tool_calls,omitempty"`
}

type chatRequest struct {
	Model       string            `json:"model"`
	Messages    []outgoingMessage `json:"messages"`
	Stream      bool              `json:"stream"`
	MaxTokens   int               `json:"max_tokens,omitempty"`
	Temperature float64           `json:"temperature,omitempty"`
	Tools       []toolDefinition  `json:"tools,omitempty"`
}

func convertMessages(messages []ai.Message) []outgoingMessage {
	out := make([]outgoingMessage, 0, len(messages))
	for _, message := range messages {
		converted := outgoingMessage{
			Role:       message.Role,
			Content:    message.Content,
			ToolCallID: message.ToolCallID,
			Name:       message.Name,
		}
		for _, call := range message.ToolCalls {
			item := outgoingToolCall{ID: call.ID, Type: "function"}
			item.Function.Name = call.Name
			item.Function.Arguments = string(call.Input)
			if item.Function.Arguments == "" {
				item.Function.Arguments = "{}"
			}
			converted.ToolCalls = append(converted.ToolCalls, item)
		}
		out = append(out, converted)
	}
	return out
}

type streamChunk struct {
	Choices []struct {
		Delta struct {
			Content   string `json:"content"`
			ToolCalls []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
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

	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 || bytes.HasPrefix(line, []byte(":")) {
			continue
		}
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		data := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
		if bytes.Equal(data, []byte("[DONE]")) {
			break
		}

		var chunk streamChunk
		if err := json.Unmarshal(data, &chunk); err != nil {
			return result, fmt.Errorf("openai: invalid stream event: %w", err)
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		choice := chunk.Choices[0]
		delta := ai.Delta{}
		if text := choice.Delta.Content; text != "" {
			if total+len(text) > maxResultBytes {
				return result, fmt.Errorf("%w: response too large", ai.ErrLimit)
			}
			total += len(text)
			delta.Text = text
			result.Text += text
		}
		for _, call := range choice.Delta.ToolCalls {
			entry, ok := pending[call.Index]
			if !ok {
				entry = &pendingTool{call: ai.ToolCall{Name: call.Function.Name}}
				pending[call.Index] = entry
			}
			if call.ID != "" {
				entry.call.ID = call.ID
			}
			if call.Function.Name != "" {
				entry.call.Name = call.Function.Name
			}
			entry.arguments.WriteString(call.Function.Arguments)
		}
		if choice.FinishReason != "" {
			result.Finish = choice.FinishReason
		}
		if err := emit(delta); err != nil {
			return result, err
		}
	}
	if err := scanner.Err(); err != nil {
		return result, err
	}

	for index := 0; index < len(pending); index++ {
		entry, ok := pending[index]
		if !ok {
			continue
		}
		entry.call.Input = json.RawMessage(entry.arguments.String())
		result.ToolCalls = append(result.ToolCalls, entry.call)
	}
	return result, nil
}

func (c *Client) buildRequest(req ai.Request) chatRequest {
	out := chatRequest{
		Model:       req.Model,
		Messages:    convertMessages(req.Messages),
		Stream:      true,
		MaxTokens:   req.MaxTokens,
		Temperature: req.Temperature,
	}
	if len(req.Tools) > 0 {
		out.Tools = make([]toolDefinition, 0, len(req.Tools))
		for _, tool := range req.Tools {
			out.Tools = append(out.Tools, toolDefinition{
				Type: "function",
				Function: functionSpec{
					Name:        tool.Name,
					Description: tool.Description,
					Parameters:  tool.InputSchema,
				},
			})
		}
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
	if !strings.HasSuffix(endpoint, "/chat/completions") {
		endpoint += "/chat/completions"
	}

	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		request.Header.Set("Content-Type", "application/json")
		if c.profile.APIKey != "" {
			request.Header.Set("Authorization", "Bearer "+c.profile.APIKey)
		}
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
		lastErr = errors.New("openai: request failed")
	}
	return nil, lastErr
}

func readStatusError(response *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBytes))
	message := strings.TrimSpace(string(data))
	if len(message) > 512 {
		message = message[:512]
	}
	return fmt.Errorf("openai: status %d: %s", response.StatusCode, audit.Redact(message))
}
