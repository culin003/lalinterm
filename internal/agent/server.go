package agent

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

const maxLineBytes = MaxRequestBytes + 4096

var (
	// ErrUnauthorized means the MCP request token is missing or wrong.
	ErrUnauthorized = errors.New("agent: unauthorized")
	// ErrUnknownMethod means the request method is not supported.
	ErrUnknownMethod = errors.New("agent: unknown method")
)

type rpcRequest struct {
	ID     any             `json:"id"`
	Method string          `json:"method"`
	Token  string          `json:"token"`
	Params json.RawMessage `json:"params"`
}

type rpcResponse struct {
	ID     any             `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// Server serves a newline-delimited JSON MCP protocol over one connection.
type Server struct {
	registry *Registry
	token    string
}

// NewServer creates an MCP server requiring token authorization.
func NewServer(registry *Registry, token string) (*Server, error) {
	if registry == nil {
		return nil, ErrNilRegistry
	}
	if len(token) < 16 {
		return nil, ErrInvalidToken
	}
	return &Server{registry: registry, token: token}, nil
}

// Serve handles requests until EOF or ctx cancellation. The caller owns conn.
func (s *Server) Serve(ctx context.Context, conn io.ReadWriteCloser) error {
	if ctx == nil {
		ctx = context.Background()
	}
	defer func() { _ = conn.Close() }()

	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 64<<10), maxLineBytes)
	writer := bufio.NewWriter(conn)

	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}

		response := s.handle(ctx, line)
		data, err := json.Marshal(response)
		if err != nil {
			return err
		}
		if _, err := writer.Write(append(data, '\n')); err != nil {
			return err
		}
		if err := writer.Flush(); err != nil {
			return err
		}
	}

	if err := scanner.Err(); err != nil {
		return err
	}
	return nil
}

func (s *Server) handle(ctx context.Context, line []byte) rpcResponse {
	var request rpcRequest
	if err := json.Unmarshal(line, &request); err != nil {
		return rpcResponse{Error: "invalid JSON"}
	}
	if subtle.ConstantTimeCompare([]byte(request.Token), []byte(s.token)) != 1 {
		return rpcResponse{ID: request.ID, Error: ErrUnauthorized.Error()}
	}

	switch request.Method {
	case "tools/list":
		tools, err := json.Marshal(s.registry.List())
		if err != nil {
			return rpcResponse{ID: request.ID, Error: err.Error()}
		}
		return rpcResponse{ID: request.ID, Result: tools}

	case "tools/call":
		var params CallRequest
		if err := json.Unmarshal(request.Params, &params); err != nil {
			return rpcResponse{ID: request.ID, Error: "invalid params"}
		}
		if strings.TrimSpace(params.ClientID) == "" {
			params.ClientID = "mcp"
		}
		result, err := s.registry.Call(ctx, params)
		if err != nil {
			return rpcResponse{ID: request.ID, Error: err.Error()}
		}
		return rpcResponse{ID: request.ID, Result: result}

	default:
		return rpcResponse{ID: request.ID, Error: ErrUnknownMethod.Error() + ": " + request.Method}
	}
}
