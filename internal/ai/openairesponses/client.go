// Package openairesponses implements the OpenAI Responses streaming provider.
package openairesponses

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

// Client streams the Responses API for one profile.
type Client struct {
	profile ai.Profile
	client  *http.Client
}

// New creates a client for profile.
func New(profile ai.Profile) (*Client, error) {
	if profile.Kind != ai.ProviderOpenAIResponses {
		return nil, fmt.Errorf("%w: responses provider requires openai_responses kind", ai.ErrInvalidConfig)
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

type inputMessage struct {
	Type    string `json:"type"`
	Role    string `json:"role"`
	Content string `json:"content"`
}

type toolDefinition struct {
	Type        string          `json:"type"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
	Strict      bool            `json:"strict,omitempty"`
}

type chatRequest struct {
	Model           string           `json:"model"`
	Input           []inputMessage   `json:"input"`
	Instructions    string           `json:"instructions,omitempty"`
	Stream          bool             `json:"stream"`
	MaxOutputTokens int              `json:"max_output_tokens,omitempty"`
	Temperature     float64          `json:"temperature,omitempty"`
	Tools           []toolDefinition `json:"tools,omitempty"`
}

type streamEvent struct {
	Type   string `json:"type"`
	Delta  string `json:"delta"`
	ItemID string `json:"item_id"`
	CallID string `json:"call_id"`
	Item   *struct {
		Type      string `json:"type"`
		CallID    string `json:"call_id"`
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"item"`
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
	pending := make(map[string]*pendingTool)
	order := make([]string, 0)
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
		if bytes.Equal(data, []byte("[DONE]")) {
			break
		}
		if eventType == "" {
			eventType = "message"
		}
		var event streamEvent
		if err := json.Unmarshal(data, &event); err != nil {
			return result, fmt.Errorf("responses: invalid stream event: %w", err)
		}
		if event.Type == "" {
			event.Type = eventType
		}

		delta := ai.Delta{}
		switch event.Type {
		case "response.output_text.delta":
			text := event.Delta
			if total+len(text) > maxResultBytes {
				return result, fmt.Errorf("%w: response too large", ai.ErrLimit)
			}
			total += len(text)
			result.Text += text
			delta.Text = text
		case "response.output_item.added":
			if event.Item == nil {
				break
			}
			key := event.Item.CallID
			if key == "" {
				key = event.ItemID
			}
			if event.Item.Type == "function_call" && key != "" {
				entry := &pendingTool{call: ai.ToolCall{ID: key, Name: event.Item.Name}}
				if event.Item.Arguments != "" {
					entry.arguments.WriteString(event.Item.Arguments)
				}
				if _, exists := pending[key]; !exists {
					order = append(order, key)
				}
				pending[key] = entry
			}
		case "response.function_call_arguments.delta":
			key := event.CallID
			if key == "" {
				key = event.ItemID
			}
			if entry, ok := pending[key]; ok {
				entry.arguments.WriteString(event.Delta)
			}
		case "response.output_item.done":
			if event.Item == nil {
				break
			}
			key := event.Item.CallID
			if key == "" {
				key = event.ItemID
			}
			if event.Item.Type == "function_call" && key != "" {
				entry, ok := pending[key]
				if !ok {
					entry = &pendingTool{call: ai.ToolCall{ID: key}}
					order = append(order, key)
				}
				entry.call.Name = event.Item.Name
				if event.Item.Arguments != "" {
					entry.arguments.Reset()
					entry.arguments.WriteString(event.Item.Arguments)
				}
				pending[key] = entry
			}
		case "response.completed":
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

	for _, key := range order {
		entry, ok := pending[key]
		if !ok {
			continue
		}
		arguments := strings.TrimSpace(entry.arguments.String())
		if arguments == "" {
			arguments = "{}"
		}
		entry.call.Input = json.RawMessage(arguments)
		result.ToolCalls = append(result.ToolCalls, entry.call)
	}
	return result, nil
}

func (c *Client) buildRequest(req ai.Request) chatRequest {
	out := chatRequest{
		Model:           req.Model,
		Stream:          true,
		MaxOutputTokens: req.MaxTokens,
		Temperature:     req.Temperature,
		Input:           make([]inputMessage, 0, len(req.Messages)),
	}
	for _, message := range req.Messages {
		if message.Role == "system" || message.Role == "developer" {
			if out.Instructions != "" {
				out.Instructions += "\n"
			}
			out.Instructions += message.Content
			continue
		}
		out.Input = append(out.Input, inputMessage{
			Type: "message", Role: message.Role, Content: message.Content,
		})
	}
	for _, tool := range req.Tools {
		schema := tool.InputSchema
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object"}`)
		}
		out.Tools = append(out.Tools, toolDefinition{
			Type:        "function",
			Name:        tool.Name,
			Description: tool.Description,
			Parameters:  schema,
		})
	}
	if out.Model == "" {
		out.Model = c.profile.Model
	}
	if out.MaxOutputTokens == 0 {
		out.MaxOutputTokens = c.profile.MaxTokens
	}
	return out
}

func (c *Client) do(ctx context.Context, body []byte) (*http.Response, error) {
	endpoint := strings.TrimRight(c.profile.BaseURL, "/")
	if !strings.HasSuffix(endpoint, "/responses") {
		endpoint += "/responses"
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
		lastErr = errors.New("responses: request failed")
	}
	return nil, lastErr
}

func readStatusError(response *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBytes))
	message := strings.TrimSpace(string(data))
	if len(message) > 512 {
		message = message[:512]
	}
	return fmt.Errorf("responses: status %d: %s", response.StatusCode, audit.Redact(message))
}
