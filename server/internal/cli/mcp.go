package cli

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
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"baton/server/pkg/protocol"
)

const (
	defaultMCPProtocolVersion = "2024-11-05"
	maxMCPMessageBytes        = 16 << 20

	jsonRPCParseError     = -32700
	jsonRPCInvalidRequest = -32600
	jsonRPCMethodNotFound = -32601
	jsonRPCInvalidParams  = -32602
	jsonRPCInternalError  = -32603
)

var supportedMCPProtocolVersions = []string{
	"2024-11-05",
	"2025-03-26",
}

var supportedMCPTargets = []string{
	"cursor",
	"claude-desktop",
	"claude-code",
	"vscode",
	"windsurf",
}

type mcpFraming int

const (
	framingLine mcpFraming = iota
	framingContentLength
)

var (
	errInvalidHeader        = errors.New("invalid MCP message header")
	errInvalidContentLength = errors.New("invalid MCP Content-Length header")
	errMissingContentLength = errors.New("missing MCP Content-Length header")
)

func newMCPCmd(deps Deps) *cobra.Command {
	var workspaceFlag, serverFlag string
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Run the Baton MCP server or configure MCP host clients",
	}
	cmd.PersistentFlags().StringVar(&workspaceFlag, "workspace", "", "Workspace slug or UUID override")
	cmd.PersistentFlags().StringVar(&serverFlag, "server", "", "Baton API server URL override")
	cmd.AddCommand(
		mcpServeCommand(deps, &workspaceFlag, &serverFlag),
		mcpConnectCommand(deps, &workspaceFlag, &serverFlag),
	)
	return cmd
}

func mcpServeCommand(deps Deps, workspaceFlag, serverFlag *string) *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Serve Baton tools over stdio using the Model Context Protocol",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			srvURL := strings.TrimSpace(*serverFlag)
			if cmd.Flags().Changed("server") {
				if _, err := parseBaseURL(srvURL); err != nil {
					return UsageError{err}
				}
			}
			server := &mcpStdioServer{
				cmd:           cmd,
				deps:          deps,
				workspaceFlag: strings.TrimSpace(*workspaceFlag),
				serverFlag:    srvURL,
				serverChanged: cmd.Flags().Changed("server"),
				slugCache:     make(map[string]string),
			}
			return server.serve(cmd.Context())
		},
	}
}

type framedMCPInput struct {
	mode    mcpFraming
	payload []byte
	err     error
}

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpToolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type mcpTextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type mcpCallToolResult struct {
	Content   []mcpTextContent   `json:"content"`
	IsError   bool               `json:"isError"`
	decodeErr *mcpArgDecodeError
}

type mcpStdioServer struct {
	cmd           *cobra.Command
	deps          Deps
	workspaceFlag string
	serverFlag    string
	serverChanged bool

	mu        sync.Mutex
	slugCache map[string]string
}

func (s *mcpStdioServer) rawOut() io.Writer {
	out := s.cmd.OutOrStdout()
	if wrapped, ok := out.(redactingWriter); ok {
		return wrapped.Writer
	}
	return out
}

func (s *mcpStdioServer) serve(ctx context.Context) error {
	in := s.cmd.InOrStdin()
	out := s.rawOut()

	messages := make(chan framedMCPInput, 1)
	go func() {
		defer close(messages)
		reader := bufio.NewReader(in)
		for {
			mode, payload, err := readMCPMessage(reader)
			if errors.Is(err, io.EOF) {
				return
			}
			select {
			case messages <- framedMCPInput{mode: mode, payload: payload, err: err}:
			case <-ctx.Done():
				return
			}
			if err != nil && !errors.Is(err, errInvalidHeader) && !errors.Is(err, errInvalidContentLength) && !errors.Is(err, errMissingContentLength) {
				return
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return nil
		case msg, ok := <-messages:
			if !ok {
				return nil
			}
			if msg.err != nil {
				if errors.Is(msg.err, errInvalidHeader) || errors.Is(msg.err, errInvalidContentLength) || errors.Is(msg.err, errMissingContentLength) {
					resp := newJSONRPCErrorResponse(json.RawMessage("null"), jsonRPCParseError, msg.err.Error())
					if writeErr := writeMCPResponse(out, msg.mode, resp); writeErr != nil {
						return writeErr
					}
					continue
				}
				return fmt.Errorf("read MCP stdio stream: %w", msg.err)
			}
			reply, shouldReply := s.handlePayload(ctx, msg.payload)
			if !shouldReply {
				continue
			}
			if err := writeMCPPayload(out, msg.mode, reply); err != nil {
				return fmt.Errorf("write MCP stdio stream: %w", err)
			}
		}
	}
}

func isMIMEHeaderName(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || trimmed != name {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		isAlpha := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')
		isDigit := ch >= '0' && ch <= '9'
		if !isAlpha && !isDigit && ch != '-' && ch != '_' {
			return false
		}
	}
	return true
}

func readMCPMessage(reader *bufio.Reader) (mcpFraming, []byte, error) {
	var first byte
	for {
		b, err := reader.ReadByte()
		if err != nil {
			return framingLine, nil, err
		}
		if b == ' ' || b == '\t' || b == '\r' || b == '\n' {
			continue
		}
		first = b
		if err := reader.UnreadByte(); err != nil {
			return framingLine, nil, err
		}
		break
	}

	if first == '{' || first == '[' {
		line, err := reader.ReadBytes('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return framingLine, nil, err
		}
		return framingLine, bytes.TrimSpace(line), nil
	}

	firstLine, err := reader.ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return framingLine, nil, err
	}
	trimmedFirst := strings.TrimRight(string(firstLine), "\r\n")
	headerName, headerVal, hasColon := strings.Cut(trimmedFirst, ":")
	if !hasColon || !isMIMEHeaderName(headerName) {
		return framingLine, bytes.TrimSpace(firstLine), nil
	}

	contentLength := -1
	if strings.EqualFold(headerName, "Content-Length") {
		n, convErr := strconv.Atoi(strings.TrimSpace(headerVal))
		if convErr != nil || n < 0 || n > maxMCPMessageBytes {
			return framingContentLength, nil, errInvalidContentLength
		}
		contentLength = n
	}
	if errors.Is(err, io.EOF) {
		return framingContentLength, nil, io.ErrUnexpectedEOF
	}

	for {
		hdrLine, hdrErr := reader.ReadBytes('\n')
		if hdrErr != nil && !(errors.Is(hdrErr, io.EOF) && len(hdrLine) > 0) {
			if errors.Is(hdrErr, io.EOF) {
				return framingContentLength, nil, io.ErrUnexpectedEOF
			}
			return framingContentLength, nil, hdrErr
		}
		trimmed := strings.TrimRight(string(hdrLine), "\r\n")
		if trimmed == "" {
			break
		}
		hName, hVal, ok := strings.Cut(trimmed, ":")
		if !ok || !isMIMEHeaderName(hName) {
			return framingContentLength, nil, errInvalidHeader
		}
		if strings.EqualFold(hName, "Content-Length") {
			n, convErr := strconv.Atoi(strings.TrimSpace(hVal))
			if convErr != nil || n < 0 || n > maxMCPMessageBytes {
				return framingContentLength, nil, errInvalidContentLength
			}
			contentLength = n
		}
		if errors.Is(hdrErr, io.EOF) {
			return framingContentLength, nil, io.ErrUnexpectedEOF
		}
	}

	if contentLength < 0 {
		return framingContentLength, nil, errMissingContentLength
	}
	body := make([]byte, contentLength)
	if _, err := io.ReadFull(reader, body); err != nil {
		if errors.Is(err, io.EOF) {
			return framingContentLength, nil, io.ErrUnexpectedEOF
		}
		return framingContentLength, nil, err
	}
	return framingContentLength, body, nil
}

func writeMCPResponse(out io.Writer, mode mcpFraming, resp jsonRPCResponse) error {
	payload, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	return writeMCPPayload(out, mode, payload)
}

func writeMCPPayload(out io.Writer, mode mcpFraming, payload []byte) error {
	safe := []byte(redactTokens(string(payload)))
	var buf bytes.Buffer
	switch mode {
	case framingContentLength:
		fmt.Fprintf(&buf, "Content-Length: %d\r\n\r\n", len(safe))
		buf.Write(safe)
	default:
		buf.Write(safe)
		buf.WriteByte('\n')
	}
	_, err := out.Write(buf.Bytes())
	return err
}

func newJSONRPCErrorResponse(id json.RawMessage, code int, message string) jsonRPCResponse {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return jsonRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error: &jsonRPCError{
			Code:    code,
			Message: redactTokens(message),
		},
	}
}

func (s *mcpStdioServer) handlePayload(ctx context.Context, payload []byte) ([]byte, bool) {
	trimmed := bytes.TrimSpace(payload)
	if len(trimmed) == 0 {
		return nil, false
	}
	if trimmed[0] == '[' {
		var batch []json.RawMessage
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			resp, _ := json.Marshal(newJSONRPCErrorResponse(json.RawMessage("null"), jsonRPCParseError, "Invalid JSON-RPC payload"))
			return resp, true
		}
		if len(batch) == 0 {
			resp, _ := json.Marshal(newJSONRPCErrorResponse(json.RawMessage("null"), jsonRPCInvalidRequest, "Empty JSON-RPC batch"))
			return resp, true
		}
		responses := make([]jsonRPCResponse, 0, len(batch))
		for _, item := range batch {
			if resp, ok := s.handleSingle(ctx, item); ok {
				responses = append(responses, resp)
			}
		}
		if len(responses) == 0 {
			return nil, false
		}
		encoded, _ := json.Marshal(responses)
		return encoded, true
	}

	resp, ok := s.handleSingle(ctx, trimmed)
	if !ok {
		return nil, false
	}
	encoded, _ := json.Marshal(resp)
	return encoded, true
}

func (s *mcpStdioServer) handleSingle(ctx context.Context, raw []byte) (jsonRPCResponse, bool) {
	var rawFields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rawFields); err != nil || rawFields == nil {
		return newJSONRPCErrorResponse(json.RawMessage("null"), jsonRPCParseError, "Parse error"), true
	}
	_, hasID := rawFields["id"]

	var req jsonRPCRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return newJSONRPCErrorResponse(rawFields["id"], jsonRPCInvalidRequest, "Invalid JSON-RPC request"), true
	}

	if strings.HasPrefix(req.Method, "notifications/") && !hasID {
		return jsonRPCResponse{}, false
	}
	if !hasID {
		if req.JSONRPC != "2.0" || req.Method == "" {
			return newJSONRPCErrorResponse(json.RawMessage("null"), jsonRPCInvalidRequest, "Invalid JSON-RPC request"), true
		}
		return jsonRPCResponse{}, false
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		return newJSONRPCErrorResponse(req.ID, jsonRPCInvalidRequest, "Invalid JSON-RPC request"), true
	}

	if strings.HasPrefix(req.Method, "notifications/") {
		return jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}, true
	}

	switch req.Method {
	case "initialize":
		return s.handleInitialize(req), true
	case "ping":
		return jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}, true
	case "resources/list":
		return jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"resources": batonMCPResources()}}, true
	case "resources/read":
		return s.handleResourcesRead(ctx, req), true
	case "resources/templates/list":
		return jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"resourceTemplates": []any{}}}, true
	case "prompts/list":
		return jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"prompts": batonMCPPrompts()}}, true
	case "prompts/get":
		return s.handlePromptsGet(req), true
	case "tools/list":
		return jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"tools": availableMCPTools()}}, true
	case "tools/call":
		return s.handleToolsCall(ctx, req), true
	default:
		return newJSONRPCErrorResponse(req.ID, jsonRPCMethodNotFound, fmt.Sprintf("Method not found: %s", req.Method)), true
	}
}

func (s *mcpStdioServer) handleInitialize(req jsonRPCRequest) jsonRPCResponse {
	var params struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if len(req.Params) > 0 && string(req.Params) != "null" {
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return newJSONRPCErrorResponse(req.ID, jsonRPCInvalidParams, "Invalid initialize params")
		}
	}
	protocolVersion := defaultMCPProtocolVersion
	if slices.Contains(supportedMCPProtocolVersions, params.ProtocolVersion) {
		protocolVersion = params.ProtocolVersion
	}
	return jsonRPCResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result: map[string]any{
			"protocolVersion": protocolVersion,
			"capabilities": map[string]any{
				"tools":     map[string]any{},
				"resources": map[string]any{},
				"prompts":   map[string]any{},
			},
			"serverInfo": map[string]any{
				"name":    "baton",
				"version": s.deps.version(),
			},
		},
	}
}

type mcpResourceDefinition struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

type mcpResourceContent struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text"`
}

type mcpPromptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

type mcpPromptDefinition struct {
	Name        string              `json:"name"`
	Description string              `json:"description,omitempty"`
	Arguments   []mcpPromptArgument `json:"arguments,omitempty"`
}

type mcpPromptMessage struct {
	Role    string         `json:"role"`
	Content mcpTextContent `json:"content"`
}

type mcpCallerRole int

const (
	mcpRoleFull mcpCallerRole = iota
	mcpRoleReadOnlyChat
	mcpRoleChatIssueCreation
	mcpRoleOrdinaryIssueRun
	mcpRoleSquadLeaderIssueRun
)

func parseRunEnvBool(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true":
		return true
	default:
		return false
	}
}

func resolveMCPCallerRole(re runEnvOverlay) (mcpCallerRole, bool) {
	if re.fromFile && (re.err != nil || re.RunToken() == "") {
		return mcpRoleReadOnlyChat, false
	}
	scope := strings.ToLower(strings.TrimSpace(re.get("BATON_RUN_SCOPE")))
	if !re.active && scope == "" {
		return mcpRoleFull, false
	}
	hasWakeup := strings.TrimSpace(re.get("BATON_WAKEUP_ID")) != ""
	if scope == protocol.ChatIssueCreationToolScope {
		if re.err == nil && re.RunToken() != "" {
			return mcpRoleChatIssueCreation, hasWakeup
		}
		return mcpRoleReadOnlyChat, false
	}
	if parseRunEnvBool(re.get("BATON_IS_CHIEF")) {
		return mcpRoleFull, hasWakeup
	}
	if scope == "chat" {
		return mcpRoleReadOnlyChat, hasWakeup
	}
	if parseRunEnvBool(re.get("BATON_IS_SQUAD_LEADER")) {
		return mcpRoleSquadLeaderIssueRun, hasWakeup
	}
	return mcpRoleOrdinaryIssueRun, hasWakeup
}

func isReadOnlyChatMCPTool(name string, allowIssueCreation bool) bool {
	if name == "baton_create_issue" {
		return allowIssueCreation
	}
	if isDocExtraMCPTool(name) {
		return true
	}
	switch name {
	case "baton_plugin_data_put", "baton_plugin_data_delete", "baton_issue_aggregate", "baton_list_workspaces", "baton_list_issues", "baton_get_issue", "baton_issue_dependencies", "baton_issue_property_list", "baton_list_roster", "baton_doc_get", "baton_doc_update", "baton_doc_edit", "baton_doc_history", "baton_doc_search", "baton_doc_comment_list", "baton_doc_comment_add",
		"baton_wakeup_schedule", "baton_wakeup_list", "baton_wakeup_cancel", "baton_download_attachment":
		return true
	default:
		return isChiefOpsReadOnlyMCPTool(name)
	}
}

func isReadOnlyMCPTool(name string) bool {
	re := loadRunEnv()
	allowIssueCreation := re.err == nil && re.RunToken() != "" && re.get("BATON_RUN_SCOPE") == protocol.ChatIssueCreationToolScope
	return isReadOnlyChatMCPTool(name, allowIssueCreation)
}

func isIssueRunMCPTool(name string, isSquadLeader, hasWakeup bool) bool {
	if name == "baton_assign_issue" {
		return isSquadLeader
	}
	if isDocExtraMCPTool(name) {
		return true
	}
	switch name {
	case "baton_plugin_data_put", "baton_plugin_data_delete", "baton_issue_aggregate",
		"baton_list_workspaces", "baton_list_issues", "baton_get_issue", "baton_download_attachment",
		"baton_create_issue", "baton_issue_dependencies", "baton_add_issue_dependency", "baton_remove_issue_dependency",
		"baton_move_issue", "baton_add_comment", "baton_list_roster",
		"baton_doc_edit", "baton_doc_history", "baton_doc_search", "baton_doc_comment_list", "baton_doc_comment_add",
		"baton_doc_get", "baton_doc_update",
		"baton_wakeup_schedule", "baton_wakeup_list", "baton_wakeup_cancel",
		"baton_peer_ask", "baton_peer_reply", "baton_issue_checkpoint",
		"baton_issue_property_list", "baton_issue_property_set",
		"baton_update_issue":
		return true
	default:
		return isChiefOpsIssueRunMCPTool(name, hasWakeup)
	}
}

func isToolAllowedForRole(name string, role mcpCallerRole, hasWakeup bool) bool {
	switch role {
	case mcpRoleFull:
		return true
	case mcpRoleReadOnlyChat:
		return isReadOnlyChatMCPTool(name, false)
	case mcpRoleChatIssueCreation:
		return isReadOnlyChatMCPTool(name, true)
	case mcpRoleOrdinaryIssueRun:
		return isIssueRunMCPTool(name, false, hasWakeup)
	case mcpRoleSquadLeaderIssueRun:
		return isIssueRunMCPTool(name, true, hasWakeup)
	default:
		return false
	}
}

func isKnownMCPTool(name string) bool {
	for _, t := range batonMCPTools() {
		if t.Name == name {
			return true
		}
	}
	return false
}

func withheldMCPToolError(name string, role mcpCallerRole) error {
	switch role {
	case mcpRoleReadOnlyChat, mcpRoleChatIssueCreation:
		return authError(fmt.Sprintf("tool %q is not available in read-only chat scope; ask a signed-in workspace member or the Chief of Staff agent to perform this action, or run it from an issue run where supported", name))
	case mcpRoleOrdinaryIssueRun:
		switch name {
		case "baton_assign_issue":
			return authError(fmt.Sprintf("tool %q is not available to an ordinary issue run; only a squad leader run, the Chief of Staff agent, or a signed-in workspace member may reassign issues. Mention a teammate with baton_add_comment or ask a question with baton_peer_ask instead", name))
		case "baton_chat_history":
			return authError(fmt.Sprintf("tool %q is not available to an issue run; only a chat run on that conversation or a signed-in workspace member may read chat history. Read the issue details and comments with baton_get_issue instead", name))
		case "baton_wakeup_checkin":
			return authError(fmt.Sprintf("tool %q is not available to a run that was not started by a wakeup; only an active wakeup run may record a silent check-in. Post an update with baton_add_comment or schedule a follow-up with baton_wakeup_schedule instead", name))
		default:
			return authError(fmt.Sprintf("tool %q is not available to an ordinary issue run; only a signed-in workspace member or the Chief of Staff agent may use it. Post a comment with baton_add_comment if a workspace member or the Chief of Staff needs to make this change", name))
		}
	case mcpRoleSquadLeaderIssueRun:
		switch name {
		case "baton_chat_history":
			return authError(fmt.Sprintf("tool %q is not available to a squad leader issue run; only a chat run on that conversation or a signed-in workspace member may read chat history. Read the issue details and comments with baton_get_issue instead", name))
		case "baton_wakeup_checkin":
			return authError(fmt.Sprintf("tool %q is not available to a squad leader run that was not started by a wakeup; only an active wakeup run may record a silent check-in. Post an update with baton_add_comment or schedule a follow-up with baton_wakeup_schedule instead", name))
		default:
			return authError(fmt.Sprintf("tool %q is not available to a squad leader issue run; only a signed-in workspace member or the Chief of Staff agent may use it. Post a comment with baton_add_comment if a workspace member or the Chief of Staff needs to make this change", name))
		}
	default:
		return authError(fmt.Sprintf("tool %q is not available in this run context", name))
	}
}

func availableMCPTools() []mcpToolDefinition {
	all := batonMCPTools()
	role, hasWakeup := resolveMCPCallerRole(loadRunEnv())
	if role == mcpRoleFull {
		return all
	}
	filtered := make([]mcpToolDefinition, 0, len(all))
	for _, tool := range all {
		if isToolAllowedForRole(tool.Name, role, hasWakeup) {
			filtered = append(filtered, tool)
		}
	}
	return filtered
}

func batonMCPResources() []mcpResourceDefinition {
	return []mcpResourceDefinition{
		{
			URI:         "baton://workspace/roster",
			Name:        "Workspace Roster",
			Description: "Active agents, squads, and runtime status in the current Baton workspace.",
			MimeType:    "application/json",
		},
		{
			URI:         "baton://issues/open",
			Name:        "Open Issues",
			Description: "Open issues in the current Baton workspace.",
			MimeType:    "application/json",
		},
	}
}

func batonMCPPrompts() []mcpPromptDefinition {
	return []mcpPromptDefinition{
		{
			Name:        "baton_deliver_issue",
			Description: "Structured workflow to inspect, implement, verify, and deliver a Baton issue.",
			Arguments: []mcpPromptArgument{
				{
					Name:        "issue",
					Description: "Issue identifier (for example BAT-12) or UUID.",
					Required:    true,
				},
			},
		},
		{
			Name:        "baton_review_pr",
			Description: "Structured multi-angle review checklist for a pull request or Baton issue delivery.",
			Arguments: []mcpPromptArgument{
				{
					Name:        "issue",
					Description: "Optional Baton issue identifier or PR reference.",
					Required:    false,
				},
			},
		},
	}
}

func (s *mcpStdioServer) handleResourcesRead(ctx context.Context, req jsonRPCRequest) jsonRPCResponse {
	var params struct {
		URI string `json:"uri"`
	}
	if len(req.Params) == 0 || json.Unmarshal(req.Params, &params) != nil || strings.TrimSpace(params.URI) == "" {
		return newJSONRPCErrorResponse(req.ID, jsonRPCInvalidParams, "Expected resource read params with a non-empty uri")
	}
	uri := strings.TrimSpace(params.URI)

	var (
		payload any
		err     error
	)
	switch uri {
	case "baton://workspace/roster":
		payload, err = s.fetchRoster(ctx, "")
	case "baton://issues/open":
		payload, err = s.fetchOpenIssues(ctx)
	default:
		return newJSONRPCErrorResponse(req.ID, jsonRPCInvalidParams, fmt.Sprintf("Unknown resource URI: %s", uri))
	}
	if err != nil {
		return newJSONRPCErrorResponse(req.ID, jsonRPCInternalError, err.Error())
	}
	encoded, marshalErr := json.MarshalIndent(payload, "", "  ")
	if marshalErr != nil {
		return newJSONRPCErrorResponse(req.ID, jsonRPCInternalError, fmt.Sprintf("encode resource %s: %v", uri, marshalErr))
	}
	return jsonRPCResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result: map[string]any{
			"contents": []mcpResourceContent{{
				URI:      uri,
				MimeType: "application/json",
				Text:     redactTokens(string(encoded)),
			}},
		},
	}
}

func (s *mcpStdioServer) fetchOpenIssues(ctx context.Context) (map[string]any, error) {
	client, wsID, err := s.resolveWorkspaceClient(ctx, "")
	if err != nil {
		return nil, err
	}
	var resp struct {
		Issues     []map[string]any `json:"issues"`
		NextCursor *string          `json:"next_cursor"`
	}
	if err := client.Do(ctx, http.MethodGet, issuesPath+"?limit=50", nil, &resp); err != nil {
		return nil, err
	}
	openIssues := make([]map[string]any, 0, len(resp.Issues))
	for _, issue := range resp.Issues {
		status, _ := issue["status_key"].(string)
		switch strings.ToLower(strings.TrimSpace(status)) {
		case "done", "cancelled", "canceled":
			continue
		default:
			openIssues = append(openIssues, issue)
		}
	}
	return map[string]any{
		"workspace_id": wsID,
		"issues":       openIssues,
	}, nil
}

func (s *mcpStdioServer) handlePromptsGet(req jsonRPCRequest) jsonRPCResponse {
	var params struct {
		Name      string            `json:"name"`
		Arguments map[string]string `json:"arguments"`
	}
	if len(req.Params) == 0 || json.Unmarshal(req.Params, &params) != nil || strings.TrimSpace(params.Name) == "" {
		return newJSONRPCErrorResponse(req.ID, jsonRPCInvalidParams, "Expected prompt get params with a prompt name")
	}
	name := strings.TrimSpace(params.Name)
	switch name {
	case "baton_deliver_issue":
		issue := strings.TrimSpace(params.Arguments["issue"])
		if issue == "" {
			return newJSONRPCErrorResponse(req.ID, jsonRPCInvalidParams, "Prompt baton_deliver_issue requires a non-empty 'issue' argument")
		}
		text := fmt.Sprintf(
			"Deliver Baton issue %s:\n"+
				"1. Call baton_get_issue for %s to inspect requirements, acceptance criteria, and recent comments.\n"+
				"2. Implement the requested change with minimal scope, honoring architecture boundaries and existing conventions.\n"+
				"3. Add or update unit/regression tests and verify build, vet, and test suites pass cleanly.\n"+
				"4. Post a concise delivery summary using baton_add_comment and move %s to the next workflow status with baton_move_issue.",
			issue, issue, issue,
		)
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"description": "Structured workflow to inspect, implement, verify, and deliver a Baton issue.",
				"messages": []mcpPromptMessage{{
					Role: "user",
					Content: mcpTextContent{
						Type: "text",
						Text: text,
					},
				}},
			},
		}
	case "baton_review_pr":
		issue := strings.TrimSpace(params.Arguments["issue"])
		target := "this pull request"
		if issue != "" {
			target = fmt.Sprintf("pull request / issue %s", issue)
		}
		text := fmt.Sprintf(
			"Review %s across four explicit angles:\n"+
				"1. Architecture & Boundaries: check package/layer direction, schema/API compatibility, and engine agnosticism.\n"+
				"2. Security & Isolation: verify workspace scoping, authz/authn checks, path validation, and secret redaction.\n"+
				"3. Concurrency & Failure Modes: verify lock ordering, race safety, timeouts, and cleanup on partial failures.\n"+
				"4. Tests & Verification: confirm deterministic regression coverage and green test runs before approving.",
			target,
		)
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"description": "Structured multi-angle review checklist for a pull request or Baton issue delivery.",
				"messages": []mcpPromptMessage{{
					Role: "user",
					Content: mcpTextContent{
						Type: "text",
						Text: text,
					},
				}},
			},
		}
	default:
		return newJSONRPCErrorResponse(req.ID, jsonRPCInvalidParams, fmt.Sprintf("Unknown prompt: %s", name))
	}
}

const issueDependencyRunDescription = " An issue waits until all its prerequisites are complete, then starts automatically if assigned for execution. A cancelled prerequisite keeps the issue blocked."

func issueDependencyMCPTool(name, description string, needsBlocker bool) mcpToolDefinition {
	required := []string{"issue"}
	properties := map[string]any{
		"issue": map[string]any{
			"type":        "string",
			"description": "Issue identifier (for example BAT-12) or UUID.",
		},
		"workspace": map[string]any{
			"type":        "string",
			"description": "Workspace slug or UUID override.",
		},
	}
	if needsBlocker {
		required = append(required, "blocker")
		properties["blocker"] = map[string]any{
			"type":        "string",
			"description": "Prerequisite issue identifier or UUID.",
		}
	}
	if !needsBlocker {
		description += issueDependencyRunDescription
	}
	return mcpToolDefinition{
		Name:        name,
		Description: description,
		InputSchema: map[string]any{
			"type":                 "object",
			"required":             required,
			"properties":           properties,
			"additionalProperties": false,
		},
	}
}

func batonMCPTools() []mcpToolDefinition {
	return append([]mcpToolDefinition{

		{
			Name: "baton_plugin_data_put", Description: "Store a JSON object or rows for a plugin bound to this run's agent. Supply project_id to restrict reads to the project's members.",
			InputSchema: map[string]any{"type": "object", "required": []string{"plugin_id", "key", "value"}, "additionalProperties": false, "properties": map[string]any{
				"plugin_id": map[string]any{"type": "string", "format": "uuid", "description": "Installed plugin UUID."},
				"key": map[string]any{
					"type":        "string",
					"pattern":     "^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$",
					"description": "Plugin data key: 1 to 64 ASCII letters, digits, dots, underscores, or hyphens starting with a letter or digit (for example 'daily-report').",
				},
				"value": map[string]any{
					"oneOf":       []any{map[string]any{"type": "object"}, map[string]any{"type": "array", "items": map[string]any{"type": "object"}}},
					"description": "JSON object or array of row objects (at most 64 KiB, no duplicate object keys; for example {\"count\":1} or [{\"id\":\"1\",\"status\":\"ok\"}]).",
				},
				"project_id": map[string]any{"type": "string", "format": "uuid", "description": "Optional project UUID for a project-scoped key."},
				"workspace":  map[string]any{"type": "string", "description": "Workspace slug or UUID override."},
			}},
		},
		{
			Name: "baton_plugin_data_delete", Description: "Delete one key of a plugin bound to this run's agent, freeing it from the plugin's 128-key limit. Supply project_id for a project-scoped key.",
			InputSchema: map[string]any{"type": "object", "required": []string{"plugin_id", "key"}, "additionalProperties": false, "properties": map[string]any{
				"plugin_id": map[string]any{"type": "string", "format": "uuid", "description": "Installed plugin UUID."},
				"key": map[string]any{
					"type":        "string",
					"pattern":     "^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$",
					"description": "Plugin data key: 1 to 64 ASCII letters, digits, dots, underscores, or hyphens starting with a letter or digit (for example 'daily-report').",
				},
				"project_id": map[string]any{"type": "string", "format": "uuid", "description": "Optional project UUID of a project-scoped key."},
				"workspace":  map[string]any{"type": "string", "description": "Workspace slug or UUID override."},
			}},
		},
		{
			Name: "baton_issue_aggregate", Description: "Count visible issues using saved-view filters, optionally grouped by status, type, label, assignee or property:<uuid>.",
			InputSchema: map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{
				"filters":    map[string]any{"type": "object", "description": "Optional saved-view filter object (for example {\"status_keys\":[\"todo\",\"in_progress\"],\"priority\":\"high\",\"assignee\":\"none\"})."},
				"group_by":   map[string]any{"type": "string", "description": "Optional grouping field: 'status', 'type', 'label', 'assignee', or 'property:<uuid>'."},
				"project_id": map[string]any{"type": "string", "format": "uuid", "description": "Optional project UUID to scope the count."},
				"workspace":  map[string]any{"type": "string", "description": "Workspace slug or UUID override."},
			}},
		},
		{
			Name:        "baton_list_workspaces",
			Description: "List Baton workspaces accessible to the authenticated user or token.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_list_issues",
			Description: "List and filter issues in a Baton workspace. Passing assignee_id 'me' or a workspace slug requires a personal login.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"workspace": map[string]any{
						"type":        "string",
						"description": "Workspace slug or UUID override.",
					},
					"status": map[string]any{
						"type":        "string",
						"description": "Filter by workflow status key (for example: todo, in_progress, in_review, done).",
					},
					"project_id": map[string]any{
						"type":        "string",
						"description": "Filter by project UUID, or 'none' for issues without a project.",
					},
					"assignee_id": map[string]any{
						"type":        "string",
						"description": "Filter by assignee ('me', 'none', 'member:<uuid>', 'agent:<uuid>', 'squad:<uuid>', or an actor UUID).",
					},
					"assignee_type": map[string]any{
						"type":        "string",
						"enum":        []string{"member", "agent", "squad"},
						"description": "Optional assignee actor type when assignee_id is a bare UUID.",
					},
					"search": map[string]any{
						"type":        "string",
						"description": "Search text matching issue identifier, title, or description.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"maximum":     200,
						"default":     50,
						"description": "Maximum number of issues to return (1 to 200).",
					},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_get_issue",
			Description: "Get full issue details, unfinished prerequisites, and recent comments by issue identifier (e.g. BAT-12) or UUID.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"issue"},
				"properties": map[string]any{
					"issue": map[string]any{
						"type":        "string",
						"description": "Issue identifier (for example BAT-12) or UUID.",
					},
					"workspace": map[string]any{
						"type":        "string",
						"description": "Workspace slug or UUID override.",
					},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_download_attachment",
			Description: "Download an attachment you can read to a new local file. Returns its path. Agent runs use a run-owned scratch directory.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"attachment_id"},
				"properties": map[string]any{
					"attachment_id": map[string]any{"type": "string", "description": "Attachment UUID."},
					"output":        map[string]any{"type": "string", "description": "Optional output path. Defaults to the attachment UUID."},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_create_issue",
			Description: "Create an issue in a Baton workspace. An agent or squad assignment triggers execution when the issue is ready. Ordinary issue runs may set title, description, status_key, priority, done_checks, and parent_id (bound issue or omitted); assignee_type/assignee_id and depends_on require a personal login, Chief of Staff, or squad leader run creating a direct sub-issue, project_id also accepts delegated issue-creation runs, and attachment_ids requires a personal login or Chief of Staff chat run." + issueDependencyRunDescription,
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"title"},
				"properties": map[string]any{
					"title": map[string]any{
						"type":        "string",
						"description": "Issue title.",
					},
					"description": map[string]any{
						"type":        "string",
						"description": "Optional Markdown description.",
					},
					"status_key": map[string]any{
						"type":        "string",
						"description": "Optional initial workflow status key (list valid keys with baton_workflow_list / baton_workflow_get or 'baton status list').",
					},
					"priority": map[string]any{
						"type":        "string",
						"enum":        []string{"urgent", "high", "medium", "low", "none"},
						"description": "Optional issue priority (defaults to none).",
					},
					"project_id": map[string]any{
						"type":        "string",
						"description": "Optional project UUID, or 'none' for no project (personal login, Chief of Staff, non-guest squad leader, or chat issue-creation runs; refused for normal issue runs).",
					},
					"assignee_type": map[string]any{
						"type":        "string",
						"enum":        []string{"member", "agent", "squad"},
						"description": "Optional assignee type: member, agent, or squad (personal login, Chief of Staff, or non-guest squad leader runs only; refused for normal agent runs).",
					},
					"assignee_id": map[string]any{
						"type":        "string",
						"description": "Optional assignee UUID, or 'me' when assignee_type is 'member' (personal login, Chief of Staff, or non-guest squad leader runs only; refused for normal agent runs).",
					},
					"parent_id": map[string]any{
						"type":        "string",
						"description": "Optional parent issue identifier or UUID.",
					},
					"attachment_ids": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Chat attachment UUIDs to carry to the new issue (personal login or Chief of Staff chat run).",
					},
					"depends_on": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Optional prerequisite issue identifiers or UUIDs (personal login, Chief of Staff, or non-guest squad leader runs only; refused for normal agent runs on create).",
					},
					"done_checks": doneChecksMCPSchema,
					"workspace": map[string]any{
						"type":        "string",
						"description": "Workspace slug or UUID override.",
					},
				},
				"additionalProperties": false,
			},
		},
		issueDependencyMCPTool("baton_issue_dependencies", "List an issue's prerequisites (waiting_on) and the issues it blocks (blocking).", false),
		issueDependencyMCPTool("baton_add_issue_dependency", "Add a prerequisite that the issue must wait for. Ordinary issue runs may modify their bound issue; squad leader runs may also modify direct sub-issues.", true),
		issueDependencyMCPTool("baton_remove_issue_dependency", "Remove a prerequisite from the issue. Ordinary issue runs may modify their bound issue; squad leader runs may also modify direct sub-issues.", true),
		{
			Name:        "baton_move_issue",
			Description: "Move an issue to a new workflow status. Ordinary issue runs move their bound issue (and squad leader runs may cancel direct sub-issues); review_summary requires a personal login or Chief of Staff run, while other runs pass review_comment_id.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"issue", "status_key"},
				"properties": map[string]any{
					"issue": map[string]any{
						"type":        "string",
						"description": "Issue identifier (for example BAT-12) or UUID.",
					},
					"status_key": map[string]any{
						"type":        "string",
						"description": "Target workflow status key in the issue's workflow (inspect workflow steps with baton_workflow_list and baton_workflow_get, or 'baton status list').",
					},
					"review_summary": map[string]any{
						"type":        "string",
						"description": "Optional delivery summary when moving into a human review step (personal login or Chief of Staff run only; other agent runs must post a comment with baton_add_comment and pass review_comment_id).",
					},
					"review_comment_id": map[string]any{
						"type":        "string",
						"description": "Optional delivery comment UUID when moving into a human review step.",
					},
					"workspace": map[string]any{
						"type":        "string",
						"description": "Workspace slug or UUID override.",
					},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_assign_issue",
			Description: "Update an issue's assignee (member, agent, squad, or none). Squad leader runs may only reassign direct sub-issues of their bound issue (not back to their own squad); assignee_id 'me' requires a personal login.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"issue", "assignee_type"},
				"properties": map[string]any{
					"issue": map[string]any{
						"type":        "string",
						"description": "Issue identifier (for example BAT-12) or UUID.",
					},
					"assignee_type": map[string]any{
						"type":        "string",
						"enum":        []string{"member", "agent", "squad", "none"},
						"description": "Assignee actor type, or 'none' to clear the assignee.",
					},
					"assignee_id": map[string]any{
						"type":        "string",
						"description": "Assignee UUID (required unless assignee_type is 'none'; accepts 'me' when assignee_type is 'member').",
					},
					"workspace": map[string]any{
						"type":        "string",
						"description": "Workspace slug or UUID override.",
					},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_add_comment",
			Description: "Post a comment on an issue (ordinary issue runs comment on their bound issue; squad leader runs may also comment on direct sub-issues). Use [Name](mention://agent/<uuid>) to notify a teammate, or pass steer_agent_id to address an agent and steer their current run. For a question use baton_peer_ask.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"issue", "body"},
				"properties": map[string]any{
					"issue": map[string]any{
						"type":        "string",
						"description": "Issue identifier (for example BAT-12) or UUID.",
					},
					"body": map[string]any{
						"type":        "string",
						"description": "Comment Markdown body.",
					},
					"reply_to_id": map[string]any{
						"type":        "string",
						"description": "Optional UUID of the comment to reply to. Defaults to the triggering comment for a comment-started issue run.",
					},
					"top_level": map[string]any{
						"type":        "boolean",
						"description": "Post outside the triggering thread. Cannot be combined with reply_to_id.",
					},
					"steer_agent_id": map[string]any{
						"type":        "string",
						"description": "Agent name or UUID. Adds a mention if needed and reports delivery as steered (awaiting acknowledgement) or queued.",
					},
					"workspace": map[string]any{
						"type":        "string",
						"description": "Workspace slug or UUID override.",
					},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_list_roster",
			Description: "List active agents and squads in a workspace. runtime_status and leader_runtime_status are online, offline, unbound, or unknown; unknown means it could not be determined and the matching runtime_online or leader_runtime_online field is omitted.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"workspace": map[string]any{
						"type":        "string",
						"description": "Workspace slug or UUID override.",
					},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_doc_edit",
			Description: "Replace a quoted passage in current Markdown",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"doc_id", "old", "new"},
				"properties": map[string]any{
					"doc_id":      map[string]any{"type": "string", "format": "uuid", "description": "Workspace document UUID."},
					"old":         map[string]any{"type": "string", "description": "Exact quoted Markdown passage in the current document (must match uniquely unless replace_all is true)."},
					"new":         map[string]any{"type": "string", "description": "Replacement Markdown text."},
					"replace_all": map[string]any{"type": "boolean", "description": "When true, replace every occurrence of old instead of requiring a single unique match."},
					"summary":     map[string]any{"type": "string", "description": "Optional change summary stored on the new document revision."},
					"workspace":   map[string]any{"type": "string", "description": "Workspace slug or UUID override."},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_doc_history",
			Description: "List grouped revisions or read a retained revision",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"doc_id"},
				"properties": map[string]any{
					"doc_id":    map[string]any{"type": "string", "format": "uuid", "description": "Workspace document UUID."},
					"revision":  map[string]any{"type": "integer", "minimum": 1, "description": "Optional 1-based revision number to read in full; omit to list grouped revision history."},
					"workspace": map[string]any{"type": "string", "description": "Workspace slug or UUID override."},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_doc_search",
			Description: "Search workspace documents",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"query"},
				"properties": map[string]any{
					"query":     map[string]any{"type": "string", "description": "Search text matched against workspace document titles and Markdown content."},
					"workspace": map[string]any{"type": "string", "description": "Workspace slug or UUID override."},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_doc_comment_list",
			Description: "Read a document discussion",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"doc_id"},
				"properties": map[string]any{
					"doc_id":    map[string]any{"type": "string", "format": "uuid", "description": "Workspace document UUID."},
					"thread":    map[string]any{"type": "string", "format": "uuid", "description": "Optional root comment UUID to filter to a single discussion thread (the root comment and its replies); omit to list all comments."},
					"workspace": map[string]any{"type": "string", "description": "Workspace slug or UUID override."},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_doc_comment_add",
			Description: "Post a document comment or reply",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"doc_id", "body"},
				"properties": map[string]any{
					"doc_id":    map[string]any{"type": "string", "format": "uuid", "description": "Workspace document UUID."},
					"body":      map[string]any{"type": "string", "description": "Comment Markdown body."},
					"parent":    map[string]any{"type": "string", "format": "uuid", "description": "Optional parent/root comment UUID to reply to in an existing discussion thread; omit to start a new thread."},
					"workspace": map[string]any{"type": "string", "description": "Workspace slug or UUID override."},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_doc_get",
			Description: "Read a workspace document (including its Markdown content and current revision) by document UUID.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"doc_id"},
				"properties": map[string]any{
					"doc_id": map[string]any{
						"type":        "string",
						"format":      "uuid",
						"description": "Workspace document UUID.",
					},
					"workspace": map[string]any{
						"type":        "string",
						"description": "Workspace slug or UUID override.",
					},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_doc_update",
			Description: "Update a workspace document with optimistic concurrency control using expected_revision.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"doc_id", "expected_revision"},
				"properties": map[string]any{
					"doc_id": map[string]any{
						"type":        "string",
						"format":      "uuid",
						"description": "Workspace document UUID.",
					},
					"expected_revision": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"description": "Expected current document revision for optimistic concurrency.",
					},
					"title": map[string]any{
						"type":        "string",
						"description": "Optional updated document title.",
					},
					"content": map[string]any{
						"type":        "string",
						"description": "Optional updated Markdown content.",
					},
					"icon": map[string]any{
						"type":        "string",
						"description": "Optional updated document icon.",
					},
					"summary": map[string]any{
						"type":        "string",
						"description": "Optional change summary stored on the new document revision.",
					},
					"archived": map[string]any{
						"type":        "boolean",
						"description": "Optional archive flag.",
					},
					"workspace": map[string]any{
						"type":        "string",
						"description": "Workspace slug or UUID override.",
					},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_wakeup_schedule",
			Description: "Schedule a time, event, or periodic wakeup on an issue or chat (defaults target from BATON_ISSUE_ID or BATON_CHAT_ID in run context). Issue runs may only target their bound issue (chat and chat_id are refused for issue runs).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"prompt"},
				"properties": map[string]any{
					"prompt": map[string]any{
						"type":        "string",
						"description": "Prompt text delivered when the wakeup fires.",
					},
					"summary": map[string]any{
						"type": "string", "maxLength": 160,
						"description": "Optional one-line summary shown in chat.",
					},
					"delay_minutes": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"description": "Minutes until the scheduled time or condition deadline.",
					},
					"fire_at": map[string]any{
						"type":        "string",
						"description": "RFC3339 scheduled time, condition deadline (default 24 hours, max 7 days), or required periodic end time.",
					},
					"condition": map[string]any{
						"type":                 "object",
						"description":          "Event to wait for or periodic check to schedule.",
						"required":             []string{"type"},
						"additionalProperties": false,
						"properties": map[string]any{
							"type": map[string]any{
								"type":        "string",
								"enum":        []string{"issue_status", "issue_assignee", "issue_label", "children_done", "pull_request", "run_finished", "member_comment", "periodic", "review_decided"},
								"description": "Event to wait for, or periodic.",
							},
							"issue": map[string]any{
								"type": "string", "description": "Watched issue identifier or UUID. Defaults to the issue target.",
							},
							"statuses": map[string]any{
								"type": "array", "items": map[string]any{"type": "string"}, "description": "Workspace status keys for issue_status.",
							},
							"pr_states": map[string]any{
								"type": "array", "items": map[string]any{"type": "string", "enum": []string{"merged", "closed", "checks_finished"}}, "description": "Pull request states for pull_request.",
							},
							"run_id":           map[string]any{"type": "string", "description": "Specific run UUID. Omit to watch future run completions on the selected issue."},
							"member_id":        map[string]any{"type": "string", "description": "Optional workspace member user UUID for member_comment."},
							"agent_id":         map[string]any{"type": "string", "description": "Optional agent UUID for run_finished on an issue."},
							"outcomes":         map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": []string{"completed", "failed", "cancelled"}}, "description": "Run outcomes for run_finished; all three by default."},
							"assignee_type":    map[string]any{"type": "string", "enum": []string{"member", "agent", "squad"}, "description": "Assignee type for issue_assignee."},
							"assignee_id":      map[string]any{"type": "string", "description": "Assignee UUID for issue_assignee."},
							"label_id":         map[string]any{"type": "string", "description": "Label UUID for issue_label."},
							"interval_minutes": map[string]any{"type": "integer", "minimum": 1, "maximum": 10080, "description": "Periodic interval. Use this or daily_time."},
							"daily_time":       map[string]any{"type": "string", "description": "Daily local time in HH:mm."},
							"time_zone":        map[string]any{"type": "string", "description": "IANA time zone for daily_time. Defaults to the originating member's profile timezone for Chief of Staff runs, otherwise UTC."},
						},
					},
					"mode":            map[string]any{"type": "string", "enum": []string{"once", "repeat"}, "description": "Event wakeups fire once by default. Periodic wakeups repeat."},
					"max_fires":       map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "description": "Cap for repeat mode. Defaults to 20."},
					"deadline_action": map[string]any{"type": "string", "enum": []string{"wake", "end"}, "description": "Wake the agent or end quietly at the deadline. Periodic rules end quietly."},
					"issue": map[string]any{
						"type":        "string",
						"description": "Optional issue identifier or UUID (defaults to BATON_ISSUE_ID when omitted).",
					},
					"chat": map[string]any{
						"type":        "string",
						"description": "Optional chat UUID (defaults to BATON_CHAT_ID when omitted).",
					},
					"chat_id": map[string]any{
						"type":        "string",
						"description": "Alias for chat UUID.",
					},
					"agent_id": map[string]any{
						"type":        "string",
						"description": "Optional agent UUID override for issue wakeups.",
					},
					"workspace": map[string]any{
						"type":        "string",
						"description": "Workspace slug or UUID override.",
					},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_wakeup_list",
			Description: "List deferred wakeups on an issue or chat (defaults target from BATON_ISSUE_ID or BATON_CHAT_ID in run context). Issue runs may only inspect their bound issue (chat and chat_id are refused for issue runs).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"issue": map[string]any{
						"type":        "string",
						"description": "Optional issue identifier or UUID (defaults to BATON_ISSUE_ID when omitted).",
					},
					"chat": map[string]any{
						"type":        "string",
						"description": "Optional chat UUID (defaults to BATON_CHAT_ID when omitted).",
					},
					"chat_id": map[string]any{
						"type":        "string",
						"description": "Alias for chat UUID.",
					},
					"workspace": map[string]any{
						"type":        "string",
						"description": "Workspace slug or UUID override.",
					},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_wakeup_cancel",
			Description: "Cancel a pending deferred wakeup by wakeup UUID. Agent runs may only cancel wakeups created by their own agent on their bound target.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{
						"type":        "string",
						"description": "Wakeup UUID to cancel.",
					},
					"wakeup_id": map[string]any{
						"type":        "string",
						"description": "Alias for wakeup UUID to cancel.",
					},
					"workspace": map[string]any{
						"type":        "string",
						"description": "Workspace slug or UUID override.",
					},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_peer_ask",
			Description: "Ask a teammate a question without transferring issue ownership (requires an active issue run targeting its bound issue). If blocked on the answer, end this turn and leave the issue open. Baton resumes the asker after the reply.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"issue", "target_agent_id", "body"},
				"properties": map[string]any{
					"issue": map[string]any{
						"type":        "string",
						"description": "Issue identifier (for example BAT-12) or UUID.",
					},
					"target_agent_id": map[string]any{
						"type":        "string",
						"description": "Target agent UUID or name.",
					},
					"body": map[string]any{
						"type":        "string",
						"description": "Question Markdown body for the target teammate agent.",
					},
					"ttl_seconds": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"description": "Optional time-to-live in seconds before the peer question expires.",
					},
					"workspace": map[string]any{
						"type":        "string",
						"description": "Workspace slug or UUID override.",
					},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_peer_reply",
			Description: "Reply to a pending peer question on an issue by ask UUID. Issue runs may only reply on their bound issue to asks addressed to their agent.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"issue", "ask_id", "body"},
				"properties": map[string]any{
					"issue": map[string]any{
						"type":        "string",
						"description": "Issue identifier (for example BAT-12) or UUID.",
					},
					"ask_id": map[string]any{
						"type":        "string",
						"description": "Peer ask UUID to answer.",
					},
					"body": map[string]any{
						"type":        "string",
						"description": "Reply Markdown body.",
					},
					"workspace": map[string]any{
						"type":        "string",
						"description": "Workspace slug or UUID override.",
					},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_issue_checkpoint",
			Description: "Record a structured milestone checkpoint on an issue and optionally enqueue a clean continuation run (requires an active issue run targeting its bound issue).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"issue", "body"},
				"properties": map[string]any{
					"issue": map[string]any{
						"type":        "string",
						"description": "Issue identifier (for example BAT-12) or UUID.",
					},
					"body": map[string]any{
						"type":        "string",
						"description": "Structured checkpoint summary for the next continuation leg.",
					},
					"continue": map[string]any{
						"type":        "boolean",
						"default":     true,
						"description": "Whether Baton should enqueue a continuation run (default true).",
					},
					"fresh_session": map[string]any{
						"type":        "boolean",
						"default":     true,
						"description": "Whether the continuation run should start in a fresh native session (default true).",
					},
					"workspace": map[string]any{
						"type":        "string",
						"description": "Workspace slug or UUID override.",
					},
				},
				"additionalProperties": false,
			},
		},
	}, slices.Concat(issuePropertyMCPTools(), chiefWorkflowMCPTools(), docExtraMCPTools(), chiefOpsMCPTools())...)
}

func toolSuccessResult(value any) mcpCallToolResult {
	var formatted []byte
	switch v := value.(type) {
	case json.RawMessage:
		var buf bytes.Buffer
		if err := json.Indent(&buf, v, "", "  "); err == nil {
			formatted = buf.Bytes()
		} else {
			formatted = v
		}
	default:
		encoded, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return toolErrorResult(fmt.Errorf("encode tool result: %w", err))
		}
		formatted = encoded
	}
	return mcpCallToolResult{
		Content: []mcpTextContent{{
			Type: "text",
			Text: redactTokens(string(formatted)),
		}},
		IsError: false,
	}
}

type mcpArgDecodeError struct {
	raw      json.RawMessage
	cause    error
	trailing bool
}

func (e *mcpArgDecodeError) Error() string {
	return formatMCPDecodeError("", e)
}

func (e *mcpArgDecodeError) Unwrap() error {
	return e.cause
}

func toolErrorResult(err error) mcpCallToolResult {
	var decodeErr *mcpArgDecodeError
	errors.As(err, &decodeErr)
	return mcpCallToolResult{
		Content: []mcpTextContent{{
			Type: "text",
			Text: redactTokens(err.Error()),
		}},
		IsError:   true,
		decodeErr: decodeErr,
	}
}

func decodeToolArgs[T any](raw json.RawMessage, dst *T) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return &mcpArgDecodeError{raw: trimmed, cause: err}
	}
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		return &mcpArgDecodeError{raw: trimmed, cause: err, trailing: true}
	}
	return nil
}

func lookupMCPToolInputSchema(toolName string) map[string]any {
	if toolName == "" {
		return nil
	}
	for _, t := range batonMCPTools() {
		if t.Name == toolName {
			return t.InputSchema
		}
	}
	return nil
}

func sortedSchemaPropertyNames(schema map[string]any) []string {
	if schema == nil {
		return nil
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok || len(props) == 0 {
		return nil
	}
	names := make([]string, 0, len(props))
	for name := range props {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func findNestedUnknownFieldAccepted(raw json.RawMessage, schema map[string]any, fieldName string) (string, []string) {
	if schema == nil {
		return "", nil
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(raw, &top) != nil {
		return "", nil
	}
	props, _ := schema["properties"].(map[string]any)
	keys := make([]string, 0, len(top))
	for k := range top {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		propSchema, _ := props[k].(map[string]any)
		if propSchema == nil {
			continue
		}
		var nestedObj map[string]json.RawMessage
		if json.Unmarshal(top[k], &nestedObj) == nil {
			if _, ok := nestedObj[fieldName]; ok {
				return k, sortedSchemaPropertyNames(propSchema)
			}
		}
		var nestedArr []map[string]json.RawMessage
		if json.Unmarshal(top[k], &nestedArr) == nil {
			itemSchema, _ := propSchema["items"].(map[string]any)
			for _, elem := range nestedArr {
				if _, ok := elem[fieldName]; ok {
					return k, sortedSchemaPropertyNames(itemSchema)
				}
			}
		}
	}
	return "", nil
}

func describeMCPExpectedType(schema map[string]any, fieldPath string, goType reflect.Type) string {
	cur := schema
	for _, seg := range strings.Split(fieldPath, ".") {
		if cur == nil {
			break
		}
		if t, _ := cur["type"].(string); t == "array" {
			cur, _ = cur["items"].(map[string]any)
			if cur == nil {
				break
			}
		}
		props, _ := cur["properties"].(map[string]any)
		cur, _ = props[seg].(map[string]any)
	}
	if cur != nil {
		switch t, _ := cur["type"].(string); t {
		case "string", "integer", "number", "boolean":
			return t
		case "object":
			return "JSON object"
		case "array":
			if items, ok := cur["items"].(map[string]any); ok {
				switch it, _ := items["type"].(string); it {
				case "string":
					return "array of strings"
				case "integer":
					return "array of integers"
				case "number":
					return "array of numbers"
				case "boolean":
					return "array of booleans"
				case "object":
					return "array of objects"
				}
			}
			return "array"
		}
	}
	for goType != nil && goType.Kind() == reflect.Pointer {
		goType = goType.Elem()
	}
	if goType == nil {
		return "valid JSON value"
	}
	switch goType.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "integer"
	case reflect.Float32, reflect.Float64:
		return "number"
	case reflect.Slice, reflect.Array:
		elem := goType.Elem()
		for elem.Kind() == reflect.Pointer {
			elem = elem.Elem()
		}
		switch elem.Kind() {
		case reflect.String:
			return "array of strings"
		case reflect.Struct, reflect.Map:
			return "array of objects"
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			return "array of integers"
		default:
			return "array"
		}
	case reflect.Struct, reflect.Map:
		return "JSON object"
	default:
		return "valid JSON value"
	}
}

func formatMCPDecodeError(toolName string, de *mcpArgDecodeError) string {
	forTool := ""
	if toolName != "" {
		forTool = " for tool " + toolName
	}
	if de.trailing {
		return "invalid arguments" + forTool + ": unexpected trailing JSON data after arguments object"
	}
	schema := lookupMCPToolInputSchema(toolName)
	var typeErr *json.UnmarshalTypeError
	if errors.As(de.cause, &typeErr) {
		if typeErr.Field == "" {
			return fmt.Sprintf("invalid arguments%s: expected a JSON object, got %s", forTool, typeErr.Value)
		}
		expected := describeMCPExpectedType(schema, typeErr.Field, typeErr.Type)
		return fmt.Sprintf("invalid argument %q%s: expected %s, got %s", typeErr.Field, forTool, expected, typeErr.Value)
	}
	if rest, ok := strings.CutPrefix(de.cause.Error(), "json: unknown field "); ok {
		fieldName := strings.Trim(rest, `"`)
		if unq, err := strconv.Unquote(rest); err == nil {
			fieldName = unq
		}
		var top map[string]json.RawMessage
		_, isTop := top[fieldName]
		if json.Unmarshal(de.raw, &top) == nil {
			_, isTop = top[fieldName]
		}
		if !isTop && len(top) > 0 {
			if parentProp, nestedAccepted := findNestedUnknownFieldAccepted(de.raw, schema, fieldName); parentProp != "" && len(nestedAccepted) > 0 {
				return fmt.Sprintf("unknown field %q in argument %q%s; accepted fields: %s", fieldName, parentProp, forTool, strings.Join(nestedAccepted, ", "))
			}
		}
		accepted := sortedSchemaPropertyNames(schema)
		if schema != nil && len(accepted) == 0 {
			return fmt.Sprintf("unknown argument %q%s: this tool accepts no arguments", fieldName, forTool)
		}
		if len(accepted) > 0 {
			return fmt.Sprintf("unknown argument %q%s; accepted arguments: %s", fieldName, forTool, strings.Join(accepted, ", "))
		}
		return fmt.Sprintf("unknown argument %q%s", fieldName, forTool)
	}
	var synErr *json.SyntaxError
	if errors.As(de.cause, &synErr) || errors.Is(de.cause, io.ErrUnexpectedEOF) {
		return fmt.Sprintf("invalid arguments%s: malformed JSON", forTool)
	}
	return fmt.Sprintf("invalid arguments%s: %s", forTool, de.cause.Error())
}

func (s *mcpStdioServer) handleToolsCall(ctx context.Context, req jsonRPCRequest) jsonRPCResponse {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if len(req.Params) == 0 || json.Unmarshal(req.Params, &params) != nil || strings.TrimSpace(params.Name) == "" {
		return newJSONRPCErrorResponse(req.ID, jsonRPCInvalidParams, "Expected tool call params with a tool name")
	}

	re := loadRunEnv()
	if !(re.fromFile && (re.err != nil || re.RunToken() == "")) {
		if role, hasWakeup := resolveMCPCallerRole(re); !isToolAllowedForRole(params.Name, role, hasWakeup) && isKnownMCPTool(params.Name) {
			return jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  toolErrorResult(withheldMCPToolError(params.Name, role)),
			}
		}
	} else if !isReadOnlyChatMCPTool(params.Name, false) && isKnownMCPTool(params.Name) {
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  toolErrorResult(withheldMCPToolError(params.Name, mcpRoleReadOnlyChat)),
		}
	}

	var (
		result mcpCallToolResult
		known  = true
	)
	switch params.Name {
	case "baton_plugin_data_put":
		result = s.callPluginDataPut(ctx, params.Arguments)
	case "baton_plugin_data_delete":
		result = s.callPluginDataDelete(ctx, params.Arguments)
	case "baton_issue_aggregate":
		result = s.callIssueAggregate(ctx, params.Arguments)
	case "baton_list_workspaces":
		result = s.callListWorkspaces(ctx, params.Arguments)
	case "baton_list_issues":
		result = s.callListIssues(ctx, params.Arguments)
	case "baton_get_issue":
		result = s.callGetIssue(ctx, params.Arguments)
	case "baton_create_issue":
		result = s.callCreateIssue(ctx, params.Arguments)
	case "baton_update_issue":
		result = s.callUpdateIssue(ctx, params.Arguments)
	case "baton_download_attachment":
		result = s.callDownloadAttachment(ctx, params.Arguments)
	case "baton_issue_dependencies":
		result = s.callIssueDependency(ctx, http.MethodGet, params.Arguments)
	case "baton_add_issue_dependency":
		result = s.callIssueDependency(ctx, http.MethodPost, params.Arguments)
	case "baton_remove_issue_dependency":
		result = s.callIssueDependency(ctx, http.MethodDelete, params.Arguments)
	case "baton_move_issue":
		result = s.callMoveIssue(ctx, params.Arguments)
	case "baton_assign_issue":
		result = s.callAssignIssue(ctx, params.Arguments)
	case "baton_add_comment":
		result = s.callAddComment(ctx, params.Arguments)
	case "baton_list_roster":
		result = s.callListRoster(ctx, params.Arguments)
	case "baton_create_agent":
		result = s.callCreateAgent(ctx, params.Arguments)
	case "baton_list_runtimes":
		result = s.callListRuntimes(ctx, params.Arguments)
	case "baton_list_runtime_models":
		result = s.callListRuntimeModels(ctx, params.Arguments)
	case "baton_doc_edit", "baton_doc_history", "baton_doc_search", "baton_doc_comment_list", "baton_doc_comment_add":
		result = s.callDocOperation(ctx, params.Name, params.Arguments)
	case "baton_doc_get":
		result = s.callDocGet(ctx, params.Arguments)
	case "baton_doc_update":
		result = s.callDocUpdate(ctx, params.Arguments)
	case "baton_wakeup_schedule":
		result = s.callWakeupSchedule(ctx, params.Arguments)
	case "baton_wakeup_list":
		result = s.callWakeupList(ctx, params.Arguments)
	case "baton_wakeup_cancel":
		result = s.callWakeupCancel(ctx, params.Arguments)
	case "baton_peer_ask":
		result = s.callPeerAsk(ctx, params.Arguments)
	case "baton_peer_reply":
		result = s.callPeerReply(ctx, params.Arguments)
	case "baton_issue_checkpoint":
		result = s.callIssueCheckpoint(ctx, params.Arguments)
	case "baton_issue_property_list":
		result = s.callIssuePropertyList(ctx, params.Arguments)
	case "baton_issue_property_set":
		result = s.callIssuePropertySet(ctx, params.Arguments)
	default:
		if r, handled := s.callExtraDocTool(ctx, params.Name, params.Arguments); handled {
			result = r
		} else {
			result, known = s.callChiefOpsTool(ctx, params.Name, params.Arguments)
		}
	}
	if !known {
		return newJSONRPCErrorResponse(req.ID, jsonRPCInvalidParams, fmt.Sprintf("Unknown tool: %s", params.Name))
	}
	if result.decodeErr != nil {
		result = mcpCallToolResult{
			Content: []mcpTextContent{{
				Type: "text",
				Text: redactTokens(formatMCPDecodeError(params.Name, result.decodeErr)),
			}},
			IsError: true,
		}
	}
	return jsonRPCResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result:  result,
	}
}

func (s *mcpStdioServer) authenticatedClient() (*Client, Config, error) {
	if re := loadRunEnv(); re.active {
		wsChanged := strings.TrimSpace(s.workspaceFlag) != ""
		client, cfg, err := buildRunTokenClient(re, s.serverFlag, s.serverChanged, s.workspaceFlag, wsChanged)
		if err != nil {
			return nil, Config{}, err
		}
		if s.deps.HTTPClient != nil {
			client.http = s.deps.HTTPClient
		}
		return client, cfg, nil
	}

	cfg, err := loadConfig()
	if err != nil {
		return nil, Config{}, err
	}
	if s.serverChanged {
		cfg.ServerURL = s.serverFlag
	}
	env := envToken()
	clientCfg := cfg
	if env != "" {
		clientCfg.Token = env
	}
	if clientCfg.Token == "" {
		return nil, Config{}, authError("you are not logged in. Run baton login")
	}
	if !validToken(clientCfg.Token) {
		return nil, Config{}, authError("invalid token format. Run baton login")
	}
	client := NewClient(clientCfg)
	if s.deps.HTTPClient != nil {
		client.http = s.deps.HTTPClient
	}
	if env == "" {
		if !s.serverChanged && cfg.TokenExpiresAt != nil && cfg.TokenExpiresAt.Sub(s.deps.Now()) < 7*24*time.Hour {
			renewToken(s.cmd, client, cfg)
		}
		client.unauthorized = authError("saved login is no longer valid. Run baton login")
	} else {
		client.unauthorized = authError("the BATON_TOKEN value was rejected by the server")
	}
	return client, cfg, nil
}

func (s *mcpStdioServer) cacheWorkspaces(serverURL string, workspaces []mcpWorkspaceInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	base := strings.TrimRight(serverURL, "/")
	for _, ws := range workspaces {
		if ws.Slug != "" && ws.ID != "" {
			s.slugCache[base+"\x00"+ws.Slug] = ws.ID
		}
	}
}

func (s *mcpStdioServer) lookupCachedSlug(serverURL, slug string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.slugCache[strings.TrimRight(serverURL, "/")+"\x00"+slug]
}

type mcpWorkspaceInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	IssuePrefix string `json:"issue_prefix,omitempty"`
	Role        string `json:"role,omitempty"`
}

func (s *mcpStdioServer) resolveWorkspaceClient(ctx context.Context, toolWorkspace string) (*Client, string, error) {
	client, cfg, err := s.authenticatedClient()
	if err != nil {
		return nil, "", err
	}

	rawWS := s.workspaceFlag
	if rawWS == "" {
		rawWS = strings.TrimSpace(toolWorkspace)
	}
	if rawWS == "" {
		rawWS = strings.TrimSpace(cfg.WorkspaceID)
	}
	if rawWS == "" {
		return nil, "", usageError("no workspace selected; pass workspace, start baton mcp serve with --workspace, or run baton workspace use")
	}

	var wsID string
	if parsed, parseErr := uuid.Parse(rawWS); parseErr == nil {
		wsID = parsed.String()
	} else {
		wsID = s.lookupCachedSlug(client.cfg.ServerURL, rawWS)
		if wsID == "" {
			if client.runAuthenticated() {
				return nil, "", authError("BATON_RUN_TOKEN cannot resolve workspace slugs; provide a workspace UUID")
			}
			var me struct {
				Workspaces []mcpWorkspaceInfo `json:"workspaces"`
			}
			if err := client.Do(ctx, http.MethodGet, "/api/me", nil, &me); err != nil {
				return nil, "", err
			}
			s.cacheWorkspaces(client.cfg.ServerURL, me.Workspaces)
			wsID = s.lookupCachedSlug(client.cfg.ServerURL, rawWS)
			if wsID == "" {
				if len(me.Workspaces) == 0 {
					return nil, "", notFoundErrorf("no workspaces available")
				}
				slugs := make([]string, 0, len(me.Workspaces))
				for _, ws := range me.Workspaces {
					slugs = append(slugs, terminalText(ws.Slug))
				}
				return nil, "", notFoundErrorf("unknown workspace %q (available slugs: %s)", rawWS, strings.Join(slugs, ", "))
			}
		}
	}

	scopedCfg := client.cfg
	scopedCfg.WorkspaceID = wsID
	scoped := NewClient(scopedCfg)
	scoped.unauthorized = client.unauthorized
	if s.deps.HTTPClient != nil {
		scoped.http = s.deps.HTTPClient
	}
	return scoped, wsID, nil
}

func (s *mcpStdioServer) callListWorkspaces(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct{}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	client, cfg, err := s.authenticatedClient()
	if err != nil {
		return toolErrorResult(err)
	}
	if client.runAuthenticated() {
		return toolSuccessResult(map[string]any{
			"default_workspace_id": cfg.WorkspaceID,
			"workspaces": []mcpWorkspaceInfo{{
				ID: cfg.WorkspaceID,
			}},
		})
	}
	var me struct {
		Workspaces []mcpWorkspaceInfo `json:"workspaces"`
	}
	if err := client.Do(ctx, http.MethodGet, "/api/me", nil, &me); err != nil {
		return toolErrorResult(err)
	}
	if me.Workspaces == nil {
		me.Workspaces = []mcpWorkspaceInfo{}
	}
	s.cacheWorkspaces(client.cfg.ServerURL, me.Workspaces)
	defaultWS := cfg.WorkspaceID
	if s.workspaceFlag != "" {
		if parsed, err := uuid.Parse(s.workspaceFlag); err == nil {
			defaultWS = parsed.String()
		} else if cached := s.lookupCachedSlug(client.cfg.ServerURL, s.workspaceFlag); cached != "" {
			defaultWS = cached
		}
	}
	return toolSuccessResult(map[string]any{
		"default_workspace_id": defaultWS,
		"workspaces":           me.Workspaces,
	})
}

func resolveListAssigneeFilter(ctx context.Context, client *Client, assigneeID, assigneeType string) (string, error) {
	val := strings.TrimSpace(assigneeID)
	kind := strings.TrimSpace(assigneeType)
	if val == "none" {
		if kind != "" && kind != "none" {
			return "", usageError("assignee_type must be omitted when assignee_id is 'none'")
		}
		return "none", nil
	}
	if val == "me" {
		if kind != "" && kind != "member" {
			return "", usageError("assignee_id 'me' is only valid for assignee_type 'member'")
		}
		me, err := client.me(ctx)
		if err != nil {
			return "", err
		}
		id, err := uuid.Parse(me.User.ID)
		if err != nil {
			return "", errors.New("the API profile has no valid user ID")
		}
		return "member:" + id.String(), nil
	}
	if prefix, candidate, ok := strings.Cut(val, ":"); ok {
		switch prefix {
		case "member", "agent", "squad":
			id, err := uuid.Parse(candidate)
			if err != nil {
				return "", usageError("assignee_id must contain a valid UUID")
			}
			if kind != "" && kind != prefix {
				return "", usageErrorf("assignee_type %q conflicts with assignee_id prefix %q", kind, prefix)
			}
			return prefix + ":" + id.String(), nil
		default:
			return "", usageError("assignee_id prefix must be member, agent, or squad")
		}
	}
	id, err := uuid.Parse(val)
	if err != nil {
		return "", usageError("assignee_id must be 'me', 'none', '<member|agent|squad>:<uuid>', or a UUID")
	}
	if kind != "" {
		switch kind {
		case "member", "agent", "squad":
			return kind + ":" + id.String(), nil
		default:
			return "", usageErrorf("invalid assignee_type %q; allowed values: member, agent, squad", truncateRejected(kind))
		}
	}
	for _, probeKind := range []string{"agent", "squad", "member"} {
		if names := client.loadActorMap(ctx, probeKind); names != nil {
			if _, ok := names[id.String()]; ok {
				return probeKind + ":" + id.String(), nil
			}
		}
	}
	return "agent:" + id.String(), nil
}

func resolveMCPAssignee(ctx context.Context, client *Client, assigneeType, assigneeID string, allowNone bool) (*apiPerson, error) {
	kind := strings.TrimSpace(assigneeType)
	rawID := strings.TrimSpace(assigneeID)
	if kind == "none" {
		if !allowNone {
			return nil, usageErrorf("invalid assignee_type %q; allowed values: member, agent, squad", truncateRejected(kind))
		}
		if rawID != "" && rawID != "none" {
			return nil, usageError("assignee_id must be omitted when assignee_type is 'none'")
		}
		return nil, nil
	}
	if kind == "" {
		return nil, usageError("assignee_type is required when setting an assignee")
	}
	switch kind {
	case "member", "agent", "squad":
	default:
		if allowNone {
			return nil, usageErrorf("invalid assignee_type %q; allowed values: member, agent, squad, none", truncateRejected(kind))
		}
		return nil, usageErrorf("invalid assignee_type %q; allowed values: member, agent, squad", truncateRejected(kind))
	}
	if rawID == "" {
		return nil, usageErrorf("assignee_id is required when assignee_type is %q", kind)
	}
	if kind == "member" && rawID == "me" {
		me, err := client.me(ctx)
		if err != nil {
			return nil, err
		}
		id, err := uuid.Parse(me.User.ID)
		if err != nil {
			return nil, errors.New("the API profile has no valid user ID")
		}
		return &apiPerson{Type: "member", ID: id.String()}, nil
	}
	if prefix, rest, ok := strings.Cut(rawID, ":"); ok && prefix == kind {
		rawID = rest
	}
	id, err := uuid.Parse(rawID)
	if err != nil {
		return nil, usageErrorf("assignee_id %q is not a valid UUID", assigneeID)
	}
	return &apiPerson{Type: kind, ID: id.String()}, nil
}

func (s *mcpStdioServer) callListIssues(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Workspace    string `json:"workspace"`
		Status       string `json:"status"`
		ProjectID    string `json:"project_id"`
		AssigneeID   string `json:"assignee_id"`
		AssigneeType string `json:"assignee_type"`
		Search       string `json:"search"`
		Limit        *int   `json:"limit"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	limit := 50
	if args.Limit != nil {
		limit = *args.Limit
		if limit < 1 || limit > 200 {
			return toolErrorResult(usageError("limit must be between 1 and 200"))
		}
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}

	query := url.Values{"limit": {strconv.Itoa(limit)}}
	if status := strings.TrimSpace(args.Status); status != "" {
		query.Add("status_key", status)
	}
	if project := strings.TrimSpace(args.ProjectID); project != "" {
		if project != "none" {
			if _, err := uuid.Parse(project); err != nil {
				return toolErrorResult(usageError("project_id must be a UUID or 'none'"))
			}
		}
		query.Set("project_id", project)
	}
	if strings.TrimSpace(args.AssigneeID) != "" {
		filter, err := resolveListAssigneeFilter(ctx, client, args.AssigneeID, args.AssigneeType)
		if err != nil {
			return toolErrorResult(err)
		}
		query.Set("assignee", filter)
	}
	if search := strings.TrimSpace(args.Search); search != "" {
		query.Set("q", search)
	}

	var resp json.RawMessage
	if err := client.Do(ctx, http.MethodGet, issuesPath+"?"+query.Encode(), nil, &resp); err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(resp)
}

func (s *mcpStdioServer) callGetIssue(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Issue     string `json:"issue"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	ref := strings.TrimSpace(args.Issue)
	if ref == "" {
		return toolErrorResult(usageError("issue is required"))
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}

	issue, err := getIssueWithDependencies(ctx, client, ref)
	if err != nil {
		return toolErrorResult(err)
	}
	var commentsEnvelope struct {
		Comments json.RawMessage `json:"comments"`
	}
	var headers http.Header
	if err := client.do(ctx, http.MethodGet, issuePath(ref)+"/comments", nil, &commentsEnvelope, &headers); err != nil {
		return toolErrorResult(err)
	}
	if len(commentsEnvelope.Comments) == 0 {
		commentsEnvelope.Comments = json.RawMessage("[]")
	}

	return toolSuccessResult(struct {
		Issue             json.RawMessage `json:"issue"`
		Comments          json.RawMessage `json:"comments"`
		CommentsTruncated bool            `json:"comments_truncated,omitempty"`
	}{
		Issue:             issue,
		Comments:          commentsEnvelope.Comments,
		CommentsTruncated: headers.Get("X-Baton-Truncated") == "true",
	})
}

func (s *mcpStdioServer) callCreateIssue(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Title         string           `json:"title"`
		Description   *string          `json:"description"`
		StatusKey     string           `json:"status_key"`
		Priority      string           `json:"priority"`
		ProjectID     string           `json:"project_id"`
		AssigneeType  string           `json:"assignee_type"`
		AssigneeID    string           `json:"assignee_id"`
		ParentID      string           `json:"parent_id"`
		DependsOn     []string         `json:"depends_on"`
		AttachmentIDs []string         `json:"attachment_ids"`
		Workspace     string           `json:"workspace"`
		DoneChecks    []issueDoneCheck `json:"done_checks"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.Title) == "" {
		return toolErrorResult(usageError("title is required"))
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	hasAssignee := strings.TrimSpace(args.AssigneeType) != "" || strings.TrimSpace(args.AssigneeID) != ""

	input := map[string]any{"title": args.Title}
	if args.DependsOn != nil {
		input["depends_on"] = args.DependsOn
	}
	if args.DoneChecks != nil {
		input["done_checks"] = args.DoneChecks
	}
	if args.AttachmentIDs != nil {
		input["attachment_ids"] = args.AttachmentIDs
	}
	if args.Description != nil {
		input["description"] = *args.Description
	}
	if status := strings.TrimSpace(args.StatusKey); status != "" {
		input["status_key"] = status
	}
	if priority := strings.TrimSpace(args.Priority); priority != "" {
		input["priority"] = priority
	}
	if project := strings.TrimSpace(args.ProjectID); project != "" {
		if project == "none" {
			input["project_id"] = nil
		} else {
			id, err := uuid.Parse(project)
			if err != nil {
				return toolErrorResult(usageError("project_id must be a UUID or 'none'"))
			}
			input["project_id"] = id.String()
		}
	}
	if hasAssignee {
		person, err := resolveMCPAssignee(ctx, client, args.AssigneeType, args.AssigneeID, false)
		if err != nil {
			return toolErrorResult(err)
		}
		input["assignee"] = person
	}
	if parent := strings.TrimSpace(args.ParentID); parent != "" {
		parentUUID, err := resolveIssueRefUUID(ctx, client, parent)
		if err != nil {
			return toolErrorResult(fmt.Errorf("resolve parent issue: %w", err))
		}
		input["parent_id"] = parentUUID
	}

	var created json.RawMessage
	if err := client.Do(ctx, http.MethodPost, issuesPath, input, &created); err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(created)
}

func (s *mcpStdioServer) callIssueDependency(ctx context.Context, method string, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Issue     string `json:"issue"`
		Blocker   string `json:"blocker"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	issue := strings.TrimSpace(args.Issue)
	blocker := strings.TrimSpace(args.Blocker)
	if issue == "" {
		return toolErrorResult(usageError("issue is required"))
	}
	if method != http.MethodGet && blocker == "" {
		return toolErrorResult(usageError("blocker is required"))
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	if method == http.MethodGet {
		var response json.RawMessage
		if err := client.Do(ctx, method, issueDependencyPath(issue), nil, &response); err != nil {
			return toolErrorResult(err)
		}
		return toolSuccessResult(response)
	}
	if err := changeIssueDependency(ctx, client, method, issue, blocker); err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(map[string]bool{"ok": true})
}

func (s *mcpStdioServer) callMoveIssue(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Issue           string `json:"issue"`
		StatusKey       string `json:"status_key"`
		ReviewSummary   string `json:"review_summary"`
		ReviewCommentID string `json:"review_comment_id"`
		Workspace       string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	ref := strings.TrimSpace(args.Issue)
	if ref == "" {
		return toolErrorResult(usageError("issue is required"))
	}
	status := strings.TrimSpace(args.StatusKey)
	if status == "" {
		return toolErrorResult(usageError("status_key is required"))
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}

	input := map[string]string{"status_key": status}
	if summary := strings.TrimSpace(args.ReviewSummary); summary != "" {
		input["review_summary"] = summary
	}
	if commentID := strings.TrimSpace(args.ReviewCommentID); commentID != "" {
		id, err := uuid.Parse(commentID)
		if err != nil {
			return toolErrorResult(usageError("review_comment_id must be a UUID"))
		}
		input["review_comment_id"] = id.String()
	}

	var moved json.RawMessage
	if err := client.Do(ctx, http.MethodPost, issuePath(ref)+"/move", input, &moved); err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(moved)
}

func (s *mcpStdioServer) callAssignIssue(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Issue        string `json:"issue"`
		AssigneeType string `json:"assignee_type"`
		AssigneeID   string `json:"assignee_id"`
		Workspace    string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	ref := strings.TrimSpace(args.Issue)
	if ref == "" {
		return toolErrorResult(usageError("issue is required"))
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	person, err := resolveMCPAssignee(ctx, client, args.AssigneeType, args.AssigneeID, true)
	if err != nil {
		return toolErrorResult(err)
	}

	var updated json.RawMessage
	if err := client.Do(ctx, http.MethodPatch, issuePath(ref), map[string]*apiPerson{"assignee": person}, &updated); err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(updated)
}

func (s *mcpStdioServer) callAddComment(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Issue        string  `json:"issue"`
		Body         string  `json:"body"`
		ReplyToID    string  `json:"reply_to_id"`
		TopLevel     bool    `json:"top_level"`
		SteerAgentID *string `json:"steer_agent_id"`
		Workspace    string  `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	ref := strings.TrimSpace(args.Issue)
	if ref == "" {
		return toolErrorResult(usageError("issue is required"))
	}
	if strings.TrimSpace(args.Body) == "" {
		return toolErrorResult(usageError("body is required"))
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}

	input := map[string]any{"body": args.Body}
	if args.TopLevel {
		input["top_level"] = true
	}
	if replyTo := strings.TrimSpace(args.ReplyToID); replyTo != "" {
		if args.TopLevel {
			return toolErrorResult(usageError("top_level cannot be combined with reply_to_id"))
		}
		id, err := uuid.Parse(replyTo)
		if err != nil {
			return toolErrorResult(usageError("reply_to_id must be a UUID"))
		}
		input["reply_to_id"] = id.String()
	}
	if args.SteerAgentID != nil {
		input["steer_agent_id"] = *args.SteerAgentID
	}

	var created json.RawMessage
	if err := client.Do(ctx, http.MethodPost, issuePath(ref)+"/comments", input, &created); err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(created)
}

type mcpRosterAgent struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Description    string  `json:"description,omitempty"`
	Model          string  `json:"model,omitempty"`
	RuntimeID      *string `json:"runtime_id"`
	RuntimeMachine string  `json:"runtime_machine,omitempty"`
	RuntimeCLIKind string  `json:"runtime_cli_kind,omitempty"`
	RuntimeStatus  string  `json:"runtime_status"`
	RuntimeOnline  *bool   `json:"runtime_online,omitempty"`
}

type mcpRosterSquad struct {
	ID                  string           `json:"id"`
	Name                string           `json:"name"`
	Description         string           `json:"description,omitempty"`
	Mode                string           `json:"mode"`
	LeaderAgentID       string           `json:"leader_agent_id"`
	LeaderRuntimeStatus string           `json:"leader_runtime_status"`
	LeaderRuntimeOnline *bool            `json:"leader_runtime_online,omitempty"`
	Members             []squadMemberRow `json:"members"`
}

func (s *mcpStdioServer) callListRoster(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	roster, err := s.fetchRoster(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(roster)
}

func (s *mcpStdioServer) callDocGet(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		DocID     string `json:"doc_id"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	id, err := uuid.Parse(strings.TrimSpace(args.DocID))
	if err != nil || id == uuid.Nil {
		return toolErrorResult(usageError("doc_id must be a valid UUID"))
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	var doc json.RawMessage
	if err := client.Do(ctx, http.MethodGet, docPath(id.String()), nil, &doc); err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(doc)
}

func (s *mcpStdioServer) callDocUpdate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		DocID            string  `json:"doc_id"`
		ExpectedRevision int     `json:"expected_revision"`
		Title            *string `json:"title"`
		Content          *string `json:"content"`
		Icon             *string `json:"icon"`
		Summary          *string `json:"summary"`
		Archived         *bool   `json:"archived"`
		Workspace        string  `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	id, err := uuid.Parse(strings.TrimSpace(args.DocID))
	if err != nil || id == uuid.Nil {
		return toolErrorResult(usageError("doc_id must be a valid UUID"))
	}
	if args.ExpectedRevision < 1 {
		return toolErrorResult(usageError("expected_revision must be a positive integer"))
	}
	if args.Title == nil && args.Content == nil && args.Icon == nil && args.Archived == nil {
		return toolErrorResult(usageError("provide at least one field to update (title, content, icon, or archived)"))
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	payload := map[string]any{
		"expected_revision": args.ExpectedRevision,
	}
	if args.Title != nil {
		payload["title"] = *args.Title
	}
	if args.Content != nil {
		payload["content"] = *args.Content
	}
	if args.Icon != nil {
		payload["icon"] = *args.Icon
	}
	if args.Summary != nil {
		payload["summary"] = *args.Summary
	}
	if args.Archived != nil {
		payload["archived"] = *args.Archived
	}
	var updated json.RawMessage
	if err := client.Do(ctx, http.MethodPatch, docPath(id.String()), payload, &updated); err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(updated)
}

func resolveMCPWakeupPath(issueArg, chatArg, chatIDArg string) (string, error) {
	issue := strings.TrimSpace(issueArg)
	chat := strings.TrimSpace(chatArg)
	if chat == "" {
		chat = strings.TrimSpace(chatIDArg)
	}
	if issue != "" && chat != "" {
		return "", usageError("specify at most one of issue or chat")
	}
	if issue == "" && chat == "" {
		re := loadRunEnv()
		issue = strings.TrimSpace(re.get("BATON_ISSUE_ID"))
		if issue == "" {
			chat = strings.TrimSpace(re.get("BATON_CHAT_ID"))
		}
	}
	if issue != "" {
		return issuePath(issue) + "/wakeups", nil
	}
	if chat != "" {
		cid, err := uuid.Parse(chat)
		if err != nil || cid == uuid.Nil {
			return "", usageError("chat must be a valid UUID")
		}
		return "/api/chats/" + url.PathEscape(cid.String()) + "/wakeups", nil
	}
	return "", usageError("specify issue or chat (or run with BATON_ISSUE_ID / BATON_CHAT_ID)")
}

func (s *mcpStdioServer) callWakeupSchedule(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		wakeupRuleOptions
		Prompt       string                  `json:"prompt"`
		DelayMinutes *int                    `json:"delay_minutes"`
		FireAt       string                  `json:"fire_at"`
		Issue        string                  `json:"issue"`
		Chat         string                  `json:"chat"`
		ChatID       string                  `json:"chat_id"`
		AgentID      string                  `json:"agent_id"`
		Workspace    string                  `json:"workspace"`
		Condition    *wakeupConditionPayload `json:"condition"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.Prompt) == "" {
		return toolErrorResult(usageError("prompt is required"))
	}
	path, err := resolveMCPWakeupPath(args.Issue, args.Chat, args.ChatID)
	if err != nil {
		return toolErrorResult(err)
	}
	hasDelay := args.DelayMinutes != nil
	fireAtRaw := strings.TrimSpace(args.FireAt)
	if !hasDelay && fireAtRaw == "" && args.Condition == nil {
		return toolErrorResult(usageError("provide delay_minutes, fire_at, or condition"))
	}
	if hasDelay && *args.DelayMinutes <= 0 {
		return toolErrorResult(usageError("delay_minutes must be a positive integer"))
	}
	payload := map[string]any{
		"prompt": args.Prompt,
	}
	if args.Condition != nil {
		payload["condition"] = args.Condition
	}
	args.addTo(payload)
	if hasDelay {
		payload["delay_minutes"] = *args.DelayMinutes
	}
	if fireAtRaw != "" {
		parsedTime, parseErr := time.Parse(time.RFC3339, fireAtRaw)
		if parseErr != nil {
			return toolErrorResult(usageError("fire_at must be a valid RFC3339 timestamp"))
		}
		payload["fire_at"] = parsedTime.UTC().Format(time.RFC3339Nano)
	}
	if agentRaw := strings.TrimSpace(args.AgentID); agentRaw != "" {
		aid, parseErr := uuid.Parse(agentRaw)
		if parseErr != nil || aid == uuid.Nil {
			return toolErrorResult(usageError("agent_id must be a valid UUID"))
		}
		payload["agent_id"] = aid.String()
	}

	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	var created json.RawMessage
	if err := client.Do(ctx, http.MethodPost, path, payload, &created); err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(created)
}

func (s *mcpStdioServer) callWakeupList(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Issue     string `json:"issue"`
		Chat      string `json:"chat"`
		ChatID    string `json:"chat_id"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	path, err := resolveMCPWakeupPath(args.Issue, args.Chat, args.ChatID)
	if err != nil {
		return toolErrorResult(err)
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	var resp json.RawMessage
	if err := client.Do(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(resp)
}

func (s *mcpStdioServer) callWakeupCancel(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		ID        string `json:"id"`
		WakeupID  string `json:"wakeup_id"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	rawID := strings.TrimSpace(args.ID)
	if rawID == "" {
		rawID = strings.TrimSpace(args.WakeupID)
	}
	id, err := uuid.Parse(rawID)
	if err != nil || id == uuid.Nil {
		return toolErrorResult(usageError("id must be a valid UUID"))
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	var cancelled json.RawMessage
	if err := client.Do(ctx, http.MethodPatch, "/api/wakeups/"+url.PathEscape(id.String()), map[string]any{
		"status": "cancelled",
	}, &cancelled); err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(cancelled)
}

func (s *mcpStdioServer) callPeerAsk(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Issue         string `json:"issue"`
		TargetAgentID string `json:"target_agent_id"`
		Body          string `json:"body"`
		TTLSeconds    *int   `json:"ttl_seconds"`
		Workspace     string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	ref := strings.TrimSpace(args.Issue)
	if ref == "" {
		return toolErrorResult(usageError("issue is required"))
	}
	if strings.TrimSpace(args.TargetAgentID) == "" {
		return toolErrorResult(usageError("target_agent_id is required"))
	}
	if strings.TrimSpace(args.Body) == "" {
		return toolErrorResult(usageError("body is required"))
	}
	if args.TTLSeconds != nil && *args.TTLSeconds <= 0 {
		return toolErrorResult(usageError("ttl_seconds must be a positive integer"))
	}

	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	targetID, err := resolveTargetAgentID(ctx, client, args.TargetAgentID)
	if err != nil {
		return toolErrorResult(err)
	}

	payload := map[string]any{
		"target_agent_id": targetID,
		"body":            args.Body,
	}
	if args.TTLSeconds != nil {
		payload["ttl_seconds"] = *args.TTLSeconds
	}
	var created json.RawMessage
	if err := client.Do(ctx, http.MethodPost, issuePath(ref)+"/peer-asks", payload, &created); err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(created)
}

func (s *mcpStdioServer) callPeerReply(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Issue     string `json:"issue"`
		AskID     string `json:"ask_id"`
		Body      string `json:"body"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	ref := strings.TrimSpace(args.Issue)
	if ref == "" {
		return toolErrorResult(usageError("issue is required"))
	}
	askID, err := uuid.Parse(strings.TrimSpace(args.AskID))
	if err != nil || askID == uuid.Nil {
		return toolErrorResult(usageError("ask_id must be a valid UUID"))
	}
	if strings.TrimSpace(args.Body) == "" {
		return toolErrorResult(usageError("body is required"))
	}

	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	var replied json.RawMessage
	path := issuePath(ref) + "/peer-asks/" + url.PathEscape(askID.String()) + "/reply"
	if err := client.Do(ctx, http.MethodPost, path, map[string]string{"body": args.Body}, &replied); err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(replied)
}

func (s *mcpStdioServer) callIssueCheckpoint(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Issue        string `json:"issue"`
		Body         string `json:"body"`
		Continue     *bool  `json:"continue"`
		FreshSession *bool  `json:"fresh_session"`
		Workspace    string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	ref := strings.TrimSpace(args.Issue)
	if ref == "" {
		return toolErrorResult(usageError("issue is required"))
	}
	if strings.TrimSpace(args.Body) == "" {
		return toolErrorResult(usageError("body is required"))
	}
	cont := true
	if args.Continue != nil {
		cont = *args.Continue
	}
	freshSession := true
	if args.FreshSession != nil {
		freshSession = *args.FreshSession
	}

	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	payload := map[string]any{
		"body":          args.Body,
		"continue":      cont,
		"fresh_session": freshSession,
	}
	var recorded json.RawMessage
	if err := client.Do(ctx, http.MethodPost, issuePath(ref)+"/checkpoints", payload, &recorded); err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(recorded)
}

func (s *mcpStdioServer) fetchRoster(ctx context.Context, workspace string) (map[string]any, error) {
	client, wsID, err := s.resolveWorkspaceClient(ctx, workspace)
	if err != nil {
		return nil, err
	}

	var agentsResp struct {
		Agents []struct {
			ID            string  `json:"id"`
			Name          string  `json:"name"`
			Description   string  `json:"description"`
			Model         string  `json:"model"`
			RuntimeID     *string `json:"runtime_id"`
			RuntimeStatus string  `json:"runtime_status"`
		} `json:"agents"`
	}
	if err := client.Do(ctx, http.MethodGet, agentsPath, nil, &agentsResp); err != nil {
		return nil, err
	}

	var squadsResp struct {
		Squads []squadRow `json:"squads"`
	}
	if err := client.Do(ctx, http.MethodGet, squadsPath, nil, &squadsResp); err != nil {
		return nil, err
	}

	runAuthenticated := client.runAuthenticated()
	var runtimesByID map[string]runtimeRow
	var runtimesList []runtimeRow
	if !runAuthenticated {
		var runtimesResp struct {
			Runtimes []runtimeRow `json:"runtimes"`
		}
		// Keep the HTTP status for the optional runtime list instead of replacing a 401 with login advice.
		runtimeClient := *client
		runtimeClient.unauthorized = nil
		if err := runtimeClient.Do(ctx, http.MethodGet, runtimesPath, nil, &runtimesResp); err != nil {
			var apiErr *APIError
			if !errors.As(err, &apiErr) || (apiErr.Status != http.StatusForbidden && apiErr.Status != http.StatusUnauthorized && apiErr.Status != http.StatusNotFound) {
				return nil, err
			}
		} else {
			runtimesList = runtimesResp.Runtimes
			runtimesByID = make(map[string]runtimeRow, len(runtimesList))
			for _, rt := range runtimesList {
				runtimesByID[rt.ID] = rt
			}
		}
	}

	agentsByID := make(map[string]mcpRosterAgent, len(agentsResp.Agents))
	rosterAgents := make([]mcpRosterAgent, 0, len(agentsResp.Agents))
	for _, a := range agentsResp.Agents {
		entry := mcpRosterAgent{
			ID:            a.ID,
			Name:          a.Name,
			Description:   a.Description,
			Model:         a.Model,
			RuntimeID:     a.RuntimeID,
			RuntimeStatus: "unknown",
		}
		switch {
		case runAuthenticated:
			switch a.RuntimeStatus {
			case "online", "offline", "unbound":
				entry.RuntimeStatus = a.RuntimeStatus
			}
		case a.RuntimeID == nil || *a.RuntimeID == "":
			entry.RuntimeStatus = "unbound"
		case runtimesList != nil:
			rt := runtimesByID[*a.RuntimeID]
			entry.RuntimeStatus = rt.status()
			entry.RuntimeMachine = rt.MachineName
			entry.RuntimeCLIKind = rt.CLIKind
		}
		if entry.RuntimeStatus != "unknown" {
			online := entry.RuntimeStatus == "online"
			entry.RuntimeOnline = &online
		}
		agentsByID[a.ID] = entry
		rosterAgents = append(rosterAgents, entry)
	}

	rosterSquads := make([]mcpRosterSquad, 0, len(squadsResp.Squads))
	for _, sq := range squadsResp.Squads {
		members := sq.Members
		if members == nil {
			members = []squadMemberRow{}
		}
		leader, ok := agentsByID[sq.LeaderAgentID]
		if !ok {
			leader.RuntimeStatus = "unknown"
		}
		rosterSquads = append(rosterSquads, mcpRosterSquad{
			ID:                  sq.ID,
			Name:                sq.Name,
			Description:         sq.Description,
			Mode:                sq.Mode,
			LeaderAgentID:       sq.LeaderAgentID,
			LeaderRuntimeStatus: leader.RuntimeStatus,
			LeaderRuntimeOnline: leader.RuntimeOnline,
			Members:             members,
		})
	}

	roster := map[string]any{
		"workspace_id": wsID,
		"agents":       rosterAgents,
		"squads":       rosterSquads,
	}
	if runtimesList != nil {
		roster["runtimes"] = runtimesList
	}
	return roster, nil
}

func mcpConnectCommand(deps Deps, workspaceFlag, serverFlag *string) *cobra.Command {
	var (
		configFile string
		serverName string
		printOnly  bool
		jsonFlag   bool
		outputFmt  string
	)
	cmd := &cobra.Command{
		Use:   "connect <target>",
		Short: "Register Baton as an MCP server in an IDE or desktop client",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if outputFmt != "table" && outputFmt != "json" {
				return usageError("--output must be table or json")
			}
			target := strings.ToLower(strings.TrimSpace(args[0]))
			if !slices.Contains(supportedMCPTargets, target) {
				return usageErrorf("unknown MCP target %q; expected %s", args[0], strings.Join(supportedMCPTargets, ", "))
			}
			name := strings.TrimSpace(serverName)
			if name == "" {
				return usageError("--server-name must not be empty")
			}

			var srvURL string
			if cmd.Flags().Changed("server") {
				srvURL = strings.TrimSpace(*serverFlag)
				if _, err := parseBaseURL(srvURL); err != nil {
					return UsageError{err}
				}
			}

			ws := strings.TrimSpace(*workspaceFlag)
			if ws == "" {
				if re := loadRunEnv(); re.active {
					if re.err != nil {
						return authError("run credentials in BATON_RUN_ENV_FILE are unavailable")
					}
					ws = strings.TrimSpace(re.get("BATON_WORKSPACE_ID"))
				} else {
					cfg, err := loadConfig()
					if err != nil {
						return err
					}
					ws = strings.TrimSpace(cfg.WorkspaceID)
				}
			}

			exe := "baton"
			if deps.Executable != nil {
				if resolved, err := deps.Executable(); err == nil && strings.TrimSpace(resolved) != "" {
					exe = resolved
				}
			}

			serveArgs := []string{"mcp", "serve"}
			if ws != "" {
				serveArgs = append(serveArgs, "--workspace", ws)
			}
			if cmd.Flags().Changed("server") {
				serveArgs = append(serveArgs, "--server", srvURL)
			}

			topKey := "mcpServers"
			entry := map[string]any{
				"command": exe,
				"args":    serveArgs,
			}
			if target == "vscode" {
				topKey = "servers"
				entry = map[string]any{
					"type":    "stdio",
					"command": exe,
					"args":    serveArgs,
				}
			}

			if printOnly {
				snippet := map[string]any{
					topKey: map[string]any{
						name: entry,
					},
				}
				encoded, err := json.MarshalIndent(snippet, "", "  ")
				if err != nil {
					return fmt.Errorf("encode MCP snippet: %w", err)
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), string(encoded))
				return err
			}

			targetPath := strings.TrimSpace(configFile)
			if targetPath == "" {
				var err error
				targetPath, err = defaultMCPConfigPath(target, deps.targetOS())
				if err != nil {
					return err
				}
			}

			if err := upsertMCPConfigFile(targetPath, topKey, name, entry); err != nil {
				return err
			}

			if jsonFlag || outputFmt == "json" {
				payload, err := json.MarshalIndent(map[string]any{
					"target":      target,
					"server_name": name,
					"config_path": targetPath,
					"command":     exe,
					"args":        serveArgs,
					"config":      entry,
				}, "", "  ")
				if err != nil {
					return fmt.Errorf("encode JSON output: %w", err)
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), string(payload))
				return err
			}

			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Configured MCP server %q for %s in %s\n", tableText(name), tableText(target), tableText(targetPath)); err != nil {
				return err
			}
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "Reload or restart %s to load Baton MCP tools.\n", mcpTargetDisplayName(target))
			return err
		},
	}

	cmd.Flags().StringVar(&configFile, "config-path", "", "Override path to the client MCP configuration file")
	cmd.Flags().StringVar(&serverName, "server-name", "baton", "Server key to register in the client configuration")
	cmd.Flags().BoolVar(&printOnly, "print", false, "Print the configuration snippet to stdout without modifying files")
	cmd.Flags().BoolVar(&jsonFlag, "json", false, "Output result as JSON")
	cmd.Flags().StringVar(&outputFmt, "output", "table", "Output format: table or json")
	return cmd
}

func defaultMCPConfigPath(target, goos string) (string, error) {
	if target == "vscode" {
		return filepath.Join(".vscode", "mcp.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find home directory: %w", err)
	}
	switch target {
	case "cursor":
		return filepath.Join(home, ".cursor", "mcp.json"), nil
	case "claude-desktop":
		switch goos {
		case "darwin":
			return filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json"), nil
		case "windows":
			appdata := strings.TrimSpace(os.Getenv("APPDATA"))
			if appdata == "" {
				appdata = filepath.Join(home, "AppData", "Roaming")
			}
			return filepath.Join(appdata, "Claude", "claude_desktop_config.json"), nil
		default:
			return filepath.Join(home, ".config", "Claude", "claude_desktop_config.json"), nil
		}
	case "claude-code":
		return filepath.Join(home, ".claude.json"), nil
	case "windsurf":
		return filepath.Join(home, ".codeium", "windsurf", "mcp_config.json"), nil
	default:
		return "", usageErrorf("unknown MCP target %q", target)
	}
}

func mcpTargetDisplayName(target string) string {
	switch target {
	case "cursor":
		return "Cursor"
	case "claude-desktop":
		return "Claude Desktop"
	case "claude-code":
		return "Claude Code"
	case "vscode":
		return "VS Code"
	case "windsurf":
		return "Windsurf"
	default:
		return target
	}
}

func upsertMCPConfigFile(path, topKey, serverName string, entry map[string]any) error {
	rootMap := make(map[string]any)
	fileMode := os.FileMode(0o600)

	if info, statErr := os.Stat(path); statErr == nil {
		if info.IsDir() {
			return usageErrorf("%s is a directory, expected a JSON config file", path)
		}
		fileMode = info.Mode().Perm()
		raw, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) > 0 {
			dec := json.NewDecoder(bytes.NewReader(trimmed))
			dec.UseNumber()
			if err := dec.Decode(&rootMap); err != nil || rootMap == nil {
				return usageErrorf("%s contains invalid JSON configuration", path)
			}
			if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
				return usageErrorf("%s contains invalid JSON configuration", path)
			}
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("stat %s: %w", path, statErr)
	}

	var serversMap map[string]any
	if existing, exists := rootMap[topKey]; exists && existing != nil {
		cast, ok := existing.(map[string]any)
		if !ok {
			return usageErrorf("%s field %q must be a JSON object", path, topKey)
		}
		serversMap = cast
	} else {
		serversMap = make(map[string]any)
	}
	serversMap[serverName] = entry
	rootMap[topKey] = serversMap

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create config directory %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".baton-mcp-*")
	if err != nil {
		return fmt.Errorf("create temporary config file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	encoded, err := json.MarshalIndent(rootMap, "", "  ")
	if err != nil {
		tmp.Close()
		return fmt.Errorf("encode MCP configuration: %w", err)
	}
	encoded = append(encoded, '\n')

	if _, err := tmp.Write(encoded); err != nil {
		tmp.Close()
		return fmt.Errorf("write temporary config file: %w", err)
	}
	if err := tmp.Chmod(fileMode); err != nil {
		tmp.Close()
		return fmt.Errorf("set permissions on temporary config file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sync temporary config file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temporary config file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}
