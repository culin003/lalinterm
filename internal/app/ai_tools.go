package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/cooper/lalinterm/internal/agent"
	"github.com/cooper/lalinterm/internal/audit"
	"github.com/cooper/lalinterm/internal/connection"
	"github.com/cooper/lalinterm/internal/host"
	"github.com/cooper/lalinterm/internal/policy"
	remotesftp "github.com/cooper/lalinterm/internal/sftp"
	"github.com/cooper/lalinterm/internal/snippet"
)

const (
	maxAICommandBytes = 64 << 10
	maxAIFileBytes    = 64 << 10
	maxAIReadLines    = 200
)

var (
	errAIExecDisabled = errors.New("app: AI command execution is disabled")
	errAIToolInput    = errors.New("app: invalid AI tool input")
)

// registerAITools installs the tools shared by the built-in AI and (in M6d)
// MCP. Read-only tools are marked so policy can allow them without prompts.
func (r *appRuntime) registerAITools(registry *agent.Registry) error {
	tools := []agent.Tool{
		{
			Name:        "list_hosts",
			Description: "列出已保存的 SSH 主机（ID、名称、地址、用户）",
			InputSchema: json.RawMessage(`{"type":"object","properties":{}}`),
			ReadOnly:    true,
			Handler:     r.toolListHosts,
		},
		{
			Name:        "list_snippets",
			Description: "列出已保存的命令片段（ID、名称、说明、分组、标签、作用域与模板正文）；只读，不会执行命令",
			InputSchema: json.RawMessage(`{"type":"object","properties":{}}`),
			ReadOnly:    true,
			Handler:     r.toolListSnippets,
		},
		{
			Name:        "resolve_snippet",
			Description: "把一条命令片段渲染成最终命令；只读，不会执行也不会写入终端。优先复用已有片段：先用 list_snippets 找到片段，再用本工具填入变量并得到渲染结果。返回缺失变量与策略风险等级。scope 为 host/tag 的片段需要传入 pane_id 才能校验",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"snippet_id":{"type":"string"},"variables":{"type":"object","additionalProperties":{"type":"string"}},"pane_id":{"type":"string"}},"required":["snippet_id"]}`),
			ReadOnly:    true,
			Handler:     r.toolResolveSnippet,
		},
		{
			Name:        "get_session_info",
			Description: "查询一个 pane 对应的 SSH 连接信息",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"pane_id":{"type":"string"}},"required":["pane_id"]}`),
			ReadOnly:    true,
			Handler:     r.toolSessionInfo,
		},
		{
			Name:        "read_terminal",
			Description: "读取一个 pane 的最近终端输出（最多 200 行）",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"pane_id":{"type":"string"},"lines":{"type":"integer"}},"required":["pane_id"]}`),
			ReadOnly:    true,
			Handler:     r.toolReadTerminal,
		},
		{
			Name:        "sftp_list",
			Description: "列出远端目录（有界）",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"host_id":{"type":"string"},"path":{"type":"string"}},"required":["host_id","path"]}`),
			ReadOnly:    true,
			Handler:     r.toolSftpList,
		},
		{
			Name:        "read_file",
			Description: "有界读取远端文本文件（最多 64KB）",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"host_id":{"type":"string"},"path":{"type":"string"},"max_bytes":{"type":"integer"}},"required":["host_id","path"]}`),
			ReadOnly:    true,
			Handler:     r.toolReadFile,
		},
		{
			Name:        "list_tool_results",
			Description: "列出当前会话中可读取的工具结果句柄与大小",
			InputSchema: json.RawMessage(`{"type":"object","properties":{}}`),
			ReadOnly:    true,
			Handler:     r.toolListResults,
		},
		{
			Name:        "read_tool_result",
			Description: "按句柄读取之前工具结果的指定片段；句柄来自工具结果卡片或 list_tool_results",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"},"offset":{"type":"integer"},"limit":{"type":"integer"}},"required":["id"]}`),
			ReadOnly:    true,
			Handler:     r.toolReadResult,
		},
		{
			Name:        "search_tool_result",
			Description: "在之前的工具结果中按关键字搜索",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"},"pattern":{"type":"string"}},"required":["id","pattern"]}`),
			ReadOnly:    true,
			Handler:     r.toolSearchResult,
		},
		{
			Name:        "sftp_upload",
			Description: "把用户主目录下的本地文件/目录上传到远端目录（冲突自动改名）",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"host_id":{"type":"string"},"local_path":{"type":"string"},"remote_dir":{"type":"string"}},"required":["host_id","local_path","remote_dir"]}`),
			ReadOnly:    false,
			Handler:     r.toolSftpUpload,
		},
		{
			Name:        "sftp_download",
			Description: "把远端文件/目录下载到本地目录（冲突自动改名）",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"host_id":{"type":"string"},"remote_path":{"type":"string"},"local_dir":{"type":"string"}},"required":["host_id","remote_path"]}`),
			ReadOnly:    false,
			Handler:     r.toolSftpDownload,
		},
		{
			Name:        "batch_command",
			Description: "在多台主机执行同一条命令；dry_run=true 只返回计划。受保护主机跳过，所有真实执行仍需审批。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"host_ids":{"type":"array","items":{"type":"string"}},"command":{"type":"string"},"dry_run":{"type":"boolean"},"risk":{"type":"string"},"reason":{"type":"string"}},"required":["host_ids","command"]}`),
			ReadOnly:    false,
			Handler:     r.toolBatchCommand,
		},
		{
			Name:        "exec_command",
			Description: "在远端执行一次命令。必须先在设置中开启允许 AI 执行命令；所有调用仍需审批。输入需包含 risk 与 reason 字段。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"host_id":{"type":"string"},"command":{"type":"string"},"risk":{"type":"string"},"reason":{"type":"string"}},"required":["host_id","command"]}`),
			ReadOnly:    false,
			Handler:     r.toolExecCommand,
		},
	}
	for _, tool := range tools {
		if err := registry.Register(tool); err != nil {
			return err
		}
	}
	return nil
}

func toolInput(input json.RawMessage, dst any) error {
	if len(input) == 0 {
		return fmt.Errorf("%w: empty input", errAIToolInput)
	}
	if err := json.Unmarshal(input, dst); err != nil {
		return fmt.Errorf("%w: %w", errAIToolInput, err)
	}
	return nil
}

func (r *appRuntime) toolListHosts(ctx context.Context, _ json.RawMessage) (json.RawMessage, error) {
	r.mu.RLock()
	hosts := r.hosts
	r.mu.RUnlock()
	if hosts == nil {
		return nil, errors.New("app: vault is locked")
	}
	records, err := hosts.List(ctx)
	if err != nil {
		return nil, err
	}
	type summary struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Addr string `json:"addr"`
		User string `json:"user"`
	}
	out := make([]summary, 0, len(records))
	for _, record := range records {
		out = append(out, summary{ID: record.ID, Name: record.Name, Addr: record.Addr, User: record.User})
	}
	return json.Marshal(out)
}

// toolListSnippets returns saved command snippets. It is read-only: it never
// renders, inserts, or executes anything. Bodies are returned so the model can
// propose a fully rendered command, but any execution still goes through the
// normal policy-checked, approval-gated tool paths.
func (r *appRuntime) toolListSnippets(_ context.Context, _ json.RawMessage) (json.RawMessage, error) {
	r.mu.RLock()
	store := r.snippetStore
	r.mu.RUnlock()
	if store == nil {
		return json.Marshal(map[string]any{"snippets": []any{}})
	}
	items, err := store.List()
	if err != nil {
		return nil, err
	}
	type summary struct {
		ID          string        `json:"id"`
		Name        string        `json:"name"`
		Description string        `json:"description,omitempty"`
		Body        string        `json:"body"`
		Variables   []snippet.Var `json:"variables,omitempty"`
		Group       string        `json:"group,omitempty"`
		Tags        []string      `json:"tags,omitempty"`
		Scope       string        `json:"scope"`
		ScopeRef    string        `json:"scope_ref,omitempty"`
		Risk        string        `json:"risk,omitempty"`
		UseCount    int           `json:"use_count"`
	}
	out := make([]summary, 0, len(items))
	for _, item := range items {
		out = append(out, summary{
			ID:          item.ID,
			Name:        item.Name,
			Description: item.Description,
			Body:        item.Body,
			Variables:   item.Variables,
			Group:       item.Group,
			Tags:        item.Tags,
			Scope:       string(item.Scope),
			ScopeRef:    item.ScopeRef,
			Risk:        item.Risk,
			UseCount:    item.UseCount,
		})
	}
	return json.Marshal(map[string]any{"snippets": out})
}

// toolResolveSnippet renders a saved snippet into its final command. It is
// read-only: nothing is executed and nothing is written to the terminal. The
// rendered command is returned as data for the model; the frontend still runs
// the same policy check before inserting. The "ui" envelope tells the client
// which snippet produced it so the panel can offer the snippet insert path.
func (r *appRuntime) toolResolveSnippet(ctx context.Context, input json.RawMessage) (json.RawMessage, error) {
	var params struct {
		SnippetID string            `json:"snippet_id"`
		Variables map[string]string `json:"variables"`
		PaneID    string            `json:"pane_id"`
	}
	if err := toolInput(input, &params); err != nil {
		return nil, err
	}
	r.mu.RLock()
	store, aiPolicy := r.snippetStore, r.aiPolicy
	r.mu.RUnlock()
	if store == nil || aiPolicy == nil {
		return nil, errors.New("app: vault is locked")
	}
	item, err := store.Get(params.SnippetID)
	if err != nil {
		return nil, err
	}

	var hostID string
	if params.PaneID != "" {
		r.mu.RLock()
		if entry := r.sessions[params.PaneID]; entry != nil {
			hostID = entry.hostID
		}
		r.mu.RUnlock()
	}
	if err := r.snippetScopeError(ctx, item, hostID); err != nil {
		return json.Marshal(map[string]any{
			"snippet_id": item.ID,
			"name":       item.Name,
			"error":      err.Error(),
		})
	}

	values := make(map[string]string, len(item.Variables)+len(params.Variables))
	for _, v := range item.Variables {
		if v.Default != "" {
			values[v.Name] = v.Default
		}
	}
	for name, value := range params.Variables {
		values[name] = value
	}
	r.fillSnippetBuiltins(ctx, values, hostID)

	command, missing := snippet.Render(item.Body, values)
	if len(command) > maxAICommandBytes {
		return nil, fmt.Errorf("%w: rendered snippet too large", errAIToolInput)
	}
	// Always emit an array so the model can distinguish "no missing vars"
	// from an absent field.
	if missing == nil {
		missing = []string{}
	}

	out := map[string]any{
		"snippet_id": item.ID,
		"name":       item.Name,
		"body":       item.Body,
		"variables":  values,
		"missing":    missing,
		"command":    command,
	}
	if len(missing) == 0 {
		decision := string(aiPolicy.CheckCommand(command))
		out["policy"] = decision
		out["risk"] = decision
	} else {
		out["hint"] = "还有变量未填，请补全 variables 后重试"
	}
	out["ui"] = map[string]any{
		"type":       "snippet",
		"snippet_id": item.ID,
		"name":       item.Name,
		"body":       item.Body,
		"variables":  values,
	}
	return json.Marshal(out)
}

// snippetScopeError enforces host/tag-scoped snippets. A scoped snippet can
// only be verified with a pane context, so callers without one are rejected
// rather than silently allowed.
func (r *appRuntime) snippetScopeError(ctx context.Context, item snippet.Snippet, hostID string) error {
	switch item.Scope {
	case snippet.ScopeHost:
		if hostID == "" {
			return errors.New("该片段限定单台主机，需要传入 pane_id 才能校验")
		}
		if item.ScopeRef != hostID {
			return fmt.Errorf("该片段仅限主机 %s 使用", item.ScopeRef)
		}
	case snippet.ScopeTag:
		if hostID == "" {
			return errors.New("该片段限定标签主机，需要传入 pane_id 才能校验")
		}
		record, err := r.hostRecord(ctx, hostID)
		if err != nil {
			return err
		}
		for _, tag := range record.Tags {
			if strings.EqualFold(tag, item.ScopeRef) {
				return nil
			}
		}
		return fmt.Errorf("该片段需要主机标签 %q，当前主机不具备", item.ScopeRef)
	}
	return nil
}

// fillSnippetBuiltins fills host/user/hostname/date from the pane's host when
// the caller did not supply them. cwd and selection are terminal-only and are
// left for the frontend to fill.
func (r *appRuntime) fillSnippetBuiltins(ctx context.Context, values map[string]string, hostID string) {
	if hostID == "" {
		return
	}
	record, err := r.hostRecord(ctx, hostID)
	if err != nil {
		return
	}
	setSnippetDefault(values, "host", record.Name)
	setSnippetDefault(values, "user", record.User)
	setSnippetDefault(values, "hostname", record.Addr)
	setSnippetDefault(values, "date", time.Now().Format("2006-01-02"))
}

func setSnippetDefault(values map[string]string, key, value string) {
	if value == "" || values[key] != "" {
		return
	}
	values[key] = value
}

func (r *appRuntime) hostRecord(ctx context.Context, hostID string) (host.Host, error) {
	r.mu.RLock()
	hosts := r.hosts
	r.mu.RUnlock()
	if hosts == nil {
		return host.Host{}, errors.New("app: vault is locked")
	}
	return hosts.Get(ctx, hostID)
}

func (r *appRuntime) toolSessionInfo(_ context.Context, input json.RawMessage) (json.RawMessage, error) {
	var params struct {
		PaneID string `json:"pane_id"`
	}
	if err := toolInput(input, &params); err != nil {
		return nil, err
	}
	r.mu.RLock()
	entry := r.sessions[params.PaneID]
	r.mu.RUnlock()
	if entry == nil {
		return nil, fmt.Errorf("app: no session for pane %s", params.PaneID)
	}
	return json.Marshal(map[string]any{
		"pane_id": params.PaneID,
		"host_id": entry.hostID,
		"lines":   len(entry.session.Scrollback()),
	})
}

func (r *appRuntime) toolReadTerminal(_ context.Context, input json.RawMessage) (json.RawMessage, error) {
	var params struct {
		PaneID string `json:"pane_id"`
		Lines  int    `json:"lines"`
	}
	if err := toolInput(input, &params); err != nil {
		return nil, err
	}
	r.mu.RLock()
	entry := r.sessions[params.PaneID]
	r.mu.RUnlock()
	if entry == nil {
		return nil, fmt.Errorf("app: no session for pane %s", params.PaneID)
	}
	lines := params.Lines
	if lines <= 0 || lines > maxAIReadLines {
		lines = maxAIReadLines
	}
	scrollback := entry.session.Scrollback()
	if len(scrollback) > lines {
		scrollback = scrollback[len(scrollback)-lines:]
	}
	text := strings.Join(scrollback, "\n")
	if len(text) > maxAICommandBytes {
		text = text[len(text)-maxAICommandBytes:]
	}
	return json.Marshal(map[string]any{"pane_id": params.PaneID, "lines": len(scrollback), "text": text})
}

func (r *appRuntime) toolSftpList(ctx context.Context, input json.RawMessage) (json.RawMessage, error) {
	var params struct {
		HostID string `json:"host_id"`
		Path   string `json:"path"`
	}
	if err := toolInput(input, &params); err != nil {
		return nil, err
	}
	if err := validateAIRemotePath(params.Path); err != nil {
		return nil, err
	}
	session, err := r.remoteSession(params.HostID)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	entries, err := remotesftp.List(ctx, session.fs, params.Path, remotesftp.ListOptions{Limit: 200})
	if err != nil {
		return nil, err
	}
	return json.Marshal(entries)
}

func (r *appRuntime) toolReadFile(ctx context.Context, input json.RawMessage) (json.RawMessage, error) {
	var params struct {
		HostID   string `json:"host_id"`
		Path     string `json:"path"`
		MaxBytes int    `json:"max_bytes"`
	}
	if err := toolInput(input, &params); err != nil {
		return nil, err
	}
	if err := validateAIRemotePath(params.Path); err != nil {
		return nil, err
	}
	limit := params.MaxBytes
	if limit <= 0 || limit > maxAIFileBytes {
		limit = maxAIFileBytes
	}
	session, err := r.remoteSession(params.HostID)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	file, err := session.fs.Open(ctx, params.Path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)))
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"path": params.Path, "bytes": len(data), "text": string(data)})
}

func (r *appRuntime) toolSftpUpload(ctx context.Context, input json.RawMessage) (json.RawMessage, error) {
	var params struct {
		HostID    string `json:"host_id"`
		LocalPath string `json:"local_path"`
		RemoteDir string `json:"remote_dir"`
	}
	if err := toolInput(input, &params); err != nil {
		return nil, err
	}
	if err := validateAIWritablePath(params.LocalPath); err != nil {
		return nil, err
	}
	if err := validateAIRemotePath(params.RemoteDir); err != nil {
		return nil, err
	}
	session, err := r.remoteSession(params.HostID)
	if err != nil {
		return nil, err
	}
	defer session.Close()

	local, err := localFS()
	if err != nil {
		return nil, err
	}
	entry, err := local.Stat(ctx, params.LocalPath)
	if err != nil {
		return nil, err
	}
	name := filepath.Base(filepath.Clean(params.LocalPath))
	if name == "." || name == string(filepath.Separator) || name == "" {
		return nil, fmt.Errorf("%w: invalid local file name", errAIToolInput)
	}
	dest := path.Join(params.RemoteDir, name)
	if err := validateAIRemotePath(dest); err != nil {
		return nil, err
	}
	if err := remotesftp.Transfer(ctx, local, params.LocalPath, session.fs, dest,
		remotesftp.TransferOptions{
			Recursive:   entry.IsDir,
			Conflict:    remotesftp.ConflictRename,
			Concurrency: transferConcurrency(r.behaviorSettings().SFTPConcurrency),
		}); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"host_id": params.HostID, "remote_path": dest, "bytes": entry.Size})
}

func (r *appRuntime) toolSftpDownload(ctx context.Context, input json.RawMessage) (json.RawMessage, error) {
	var params struct {
		HostID     string `json:"host_id"`
		RemotePath string `json:"remote_path"`
		LocalDir   string `json:"local_dir"`
	}
	if err := toolInput(input, &params); err != nil {
		return nil, err
	}
	if err := validateAIRemotePath(params.RemotePath); err != nil {
		return nil, err
	}
	localDir := strings.TrimSpace(params.LocalDir)
	if localDir == "" {
		localDir = localHome()
	}
	if err := validateAIWritablePath(localDir); err != nil {
		return nil, err
	}
	session, err := r.remoteSession(params.HostID)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	entry, err := session.fs.Stat(ctx, params.RemotePath)
	if err != nil {
		return nil, err
	}
	local, err := remotesftp.NewLocalFS(localDir)
	if err != nil {
		return nil, err
	}
	name := path.Base(path.Clean(params.RemotePath))
	if name == "." || name == "/" || name == "" {
		return nil, fmt.Errorf("%w: invalid remote file name", errAIToolInput)
	}
	if err := remotesftp.Transfer(ctx, session.fs, params.RemotePath, local, name,
		remotesftp.TransferOptions{
			Recursive:   entry.IsDir,
			Conflict:    remotesftp.ConflictRename,
			Concurrency: transferConcurrency(r.behaviorSettings().SFTPConcurrency),
		}); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"host_id":    params.HostID,
		"local_path": filepath.Join(localDir, name),
		"bytes":      entry.Size,
	})
}

type batchResult struct {
	HostID   string `json:"host_id"`
	ExitCode int    `json:"exit_code,omitempty"`
	Stdout   string `json:"stdout,omitempty"`
	Stderr   string `json:"stderr,omitempty"`
	Skipped  string `json:"skipped,omitempty"`
	Error    string `json:"error,omitempty"`
}

func (r *appRuntime) toolBatchCommand(ctx context.Context, input json.RawMessage) (json.RawMessage, error) {
	var params struct {
		HostIDs []string `json:"host_ids"`
		Command string   `json:"command"`
		DryRun  bool     `json:"dry_run"`
		Risk    string   `json:"risk"`
		Reason  string   `json:"reason"`
	}
	if err := toolInput(input, &params); err != nil {
		return nil, err
	}
	if strings.TrimSpace(params.Command) == "" {
		return nil, fmt.Errorf("%w: command is required", errAIToolInput)
	}
	if len(params.HostIDs) == 0 || len(params.HostIDs) > 32 {
		return nil, fmt.Errorf("%w: invalid host count", errAIToolInput)
	}
	decision := r.aiPolicy.CheckCommand(params.Command)
	if decision == policy.DecisionDeny {
		return nil, fmt.Errorf("%w: empty command", errAIToolInput)
	}

	r.mu.RLock()
	hosts := r.hosts
	r.mu.RUnlock()
	if hosts == nil {
		return nil, errors.New("app: vault is locked")
	}
	seen := make(map[string]bool)
	plan := make([]batchResult, 0, len(params.HostIDs))
	for _, id := range params.HostIDs {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		record, err := hosts.Get(ctx, id)
		if err != nil {
			plan = append(plan, batchResult{HostID: id, Skipped: "host not found"})
			continue
		}
		if !r.aiPolicy.CanBroadcast(record.Protected) {
			plan = append(plan, batchResult{HostID: id, Skipped: "protected host"})
			continue
		}
		plan = append(plan, batchResult{HostID: id})
	}
	if params.DryRun {
		return json.Marshal(map[string]any{
			"dry_run": true,
			"command": params.Command,
			"risk":    params.Risk,
			"reason":  params.Reason,
			"policy":  string(decision),
			"hosts":   plan,
		})
	}

	if r.auditStore != nil {
		_ = r.auditStore.Append(audit.Event{
			Actor:  audit.ActorAI,
			Action: "batch_command",
			Result: string(decision),
		})
	}
	sem := make(chan struct{}, 5)
	var wg sync.WaitGroup
	for i := range plan {
		if plan[i].Skipped != "" {
			continue
		}
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				plan[index].Skipped = "cancelled"
				return
			}
			stdout, stderr, exit, err := r.execOnHost(ctx, plan[index].HostID, params.Command)
			plan[index].ExitCode = exit
			plan[index].Stdout = stdout
			plan[index].Stderr = stderr
			if err != nil {
				plan[index].Error = errorString(err)
			}
		}(i)
	}
	wg.Wait()
	return json.Marshal(map[string]any{
		"dry_run": false,
		"command": params.Command,
		"results": plan,
	})
}

func (r *appRuntime) toolListResults(_ context.Context, _ json.RawMessage) (json.RawMessage, error) {
	r.mu.RLock()
	store := r.aiToolStore
	r.mu.RUnlock()
	if store == nil {
		return nil, errors.New("app: vault is locked")
	}
	return json.Marshal(map[string]any{"results": store.List()})
}

func (r *appRuntime) toolReadResult(_ context.Context, input json.RawMessage) (json.RawMessage, error) {
	var params struct {
		ID     string `json:"id"`
		Offset int    `json:"offset"`
		Limit  int    `json:"limit"`
	}
	if err := toolInput(input, &params); err != nil {
		return nil, err
	}
	r.mu.RLock()
	store := r.aiToolStore
	r.mu.RUnlock()
	if store == nil {
		return nil, errors.New("app: vault is locked")
	}
	if params.Limit <= 0 || params.Limit > maxAICommandBytes {
		params.Limit = 8 << 10
	}
	data, err := store.Get(params.ID, params.Offset, params.Limit)
	if err != nil {
		return json.Marshal(map[string]any{
			"error": err.Error(),
			"hint":  "call list_tool_results to see valid ids",
		})
	}
	return json.Marshal(map[string]any{"id": params.ID, "text": string(data)})
}

func (r *appRuntime) toolSearchResult(_ context.Context, input json.RawMessage) (json.RawMessage, error) {
	var params struct {
		ID      string `json:"id"`
		Pattern string `json:"pattern"`
	}
	if err := toolInput(input, &params); err != nil {
		return nil, err
	}
	r.mu.RLock()
	store := r.aiToolStore
	r.mu.RUnlock()
	if store == nil {
		return nil, errors.New("app: vault is locked")
	}
	data, err := store.Search(params.ID, params.Pattern)
	if err != nil {
		return json.Marshal(map[string]any{
			"error": err.Error(),
			"hint":  "call list_tool_results to see valid ids",
		})
	}
	return json.Marshal(map[string]any{"id": params.ID, "text": string(data)})
}

func (r *appRuntime) toolExecCommand(ctx context.Context, input json.RawMessage) (json.RawMessage, error) {
	r.mu.RLock()
	allowed := r.aiAllowExec
	r.mu.RUnlock()
	if !allowed {
		return nil, errAIExecDisabled
	}

	var params struct {
		HostID  string `json:"host_id"`
		Command string `json:"command"`
		Risk    string `json:"risk"`
		Reason  string `json:"reason"`
	}
	if err := toolInput(input, &params); err != nil {
		return nil, err
	}
	decision := r.aiPolicy.CheckCommand(params.Command)
	if decision == policy.DecisionDeny {
		return nil, errors.New("app: empty command")
	}
	if r.auditStore != nil {
		_ = r.auditStore.Append(audit.Event{
			Actor:  audit.ActorAI,
			Action: "exec_command",
			Host:   params.HostID,
			Result: string(decision),
		})
	}

	stdout, stderr, exitCode, err := r.execOnHost(ctx, params.HostID, params.Command)
	return json.Marshal(map[string]any{
		"host_id":   params.HostID,
		"exit_code": exitCode,
		"stdout":    stdout,
		"stderr":    stderr,
		"risk":      params.Risk,
		"reason":    params.Reason,
		"error":     errorString(err),
	})
}

func (r *appRuntime) execOnHost(
	ctx context.Context, hostID, command string,
) (string, string, int, error) {
	r.mu.RLock()
	hosts, manager := r.hosts, r.conns
	r.mu.RUnlock()
	if hosts == nil || manager == nil {
		return "", "", 0, errors.New("app: vault is locked")
	}
	record, err := hosts.Get(ctx, hostID)
	if err != nil {
		return "", "", 0, err
	}
	target := connection.Target{
		HostID:  hostID,
		Addr:    net.JoinHostPort(record.Addr, fmt.Sprint(record.Port)),
		User:    record.User,
		JumpIDs: append([]string(nil), record.JumpIDs...),
	}
	lease, err := manager.Acquire(ctx, target)
	if err != nil {
		return "", "", 0, err
	}
	defer lease.Release()
	raw, err := underlyingSSHClient(lease.Client())
	if err != nil {
		return "", "", 0, err
	}
	session, err := raw.NewSession()
	if err != nil {
		return "", "", 0, err
	}
	defer func() { _ = session.Close() }()

	stdout := &limitedBuffer{limit: maxAICommandBytes}
	stderr := &limitedBuffer{limit: maxAICommandBytes}
	session.Stdout = stdout
	session.Stderr = stderr

	runCtx, cancel := context.WithTimeout(ctx, commandTimeout(r.behaviorSettings().CommandTimeoutSec))
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- session.Run(command) }()

	select {
	case err := <-done:
		exit := 0
		if err != nil {
			var exitErr *ssh.ExitError
			if errors.As(err, &exitErr) {
				exit = exitErr.ExitStatus()
				err = nil
			}
		}
		return stdout.String(), stderr.String(), exit, err
	case <-runCtx.Done():
		_ = session.Close()
		return stdout.String(), stderr.String(), -1, runCtx.Err()
	}
}

type limitedBuffer struct {
	mu        sync.Mutex
	buf       strings.Builder
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	remaining := b.limit - b.buf.Len()
	if remaining <= 0 {
		b.truncated = true
		return len(data), nil
	}
	if len(data) > remaining {
		b.buf.Write(data[:remaining])
		b.truncated = true
		return len(data), nil
	}
	return b.buf.Write(data)
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func validateAIWritablePath(value string) error {
	return validateRemotePath(value, "local path")
}

func validateAIRemotePath(value string) error {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > maxRemotePathLen || strings.ContainsFunc(value, func(r rune) bool {
		return r < 0x20 || r == 0x7f
	}) {
		return fmt.Errorf("%w: invalid remote path", errAIToolInput)
	}
	return nil
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (r *appRuntime) remoteSession(hostID string) (*remoteSession, error) {
	r.mu.RLock()
	hosts, manager := r.hosts, r.conns
	r.mu.RUnlock()
	if hosts == nil || manager == nil {
		return nil, errors.New("app: vault is locked")
	}
	record, err := hosts.Get(context.Background(), hostID)
	if err != nil {
		return nil, err
	}
	target := connection.Target{
		HostID:  hostID,
		Addr:    net.JoinHostPort(record.Addr, fmt.Sprint(record.Port)),
		User:    record.User,
		JumpIDs: append([]string(nil), record.JumpIDs...),
	}
	lease, err := manager.Acquire(context.Background(), target)
	if err != nil {
		return nil, err
	}
	sshClient, err := underlyingSSHClient(lease.Client())
	if err != nil {
		lease.Release()
		return nil, err
	}
	client, err := remotesftp.NewRemoteClient(sshClient)
	if err != nil {
		lease.Release()
		return nil, err
	}
	return &remoteSession{fs: remotesftp.NewRemoteFS(client), release: lease.Release}, nil
}
