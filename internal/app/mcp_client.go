package app

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"

	"github.com/cooper/lalinterm/internal/agent"
)

// RunMCPClient bridges stdio NDJSON to the running application's MCP socket.
// It injects the local token so external agents never need to handle it.
func RunMCPClient(configDir string) error {
	token, err := agent.LoadToken(MCPTokenPath(configDir))
	if err != nil {
		return fmt.Errorf("%w: token file: %w", errMCPUnavailable, err)
	}
	socketPath := MCPSocketPath()
	if err := agent.CheckSocket(socketPath); err != nil {
		return fmt.Errorf("%w: socket: %w", errMCPUnavailable, err)
	}
	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		return fmt.Errorf("%w: dial: %w", errMCPUnavailable, err)
	}
	defer func() { _ = conn.Close() }()

	failures := make(chan error, 2)
	go func() { failures <- stdinToMCP(conn, token) }()
	go func() { failures <- mcpToStdout(conn) }()
	return <-failures
}

func stdinToMCP(conn net.Conn, token string) error {
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var request map[string]any
		if err := json.Unmarshal(line, &request); err != nil {
			return fmt.Errorf("mcp: invalid request: %w", err)
		}
		request["token"] = token
		data, err := json.Marshal(request)
		if err != nil {
			return err
		}
		if _, err := conn.Write(append(data, '\n')); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func mcpToStdout(conn net.Conn) error {
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	writer := bufio.NewWriter(os.Stdout)
	for scanner.Scan() {
		if _, err := writer.Write(append(scanner.Bytes(), '\n')); err != nil {
			return err
		}
		if err := writer.Flush(); err != nil {
			return err
		}
	}
	return scanner.Err()
}
