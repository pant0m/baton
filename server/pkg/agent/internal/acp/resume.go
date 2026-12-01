package acp

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// RPCError represents a structured JSON-RPC 2.0 error returned by an ACP server.
type RPCError struct {
	Method  string
	Code    int
	Message string
	Data    string
}

func (e *RPCError) Error() string {
	if e.Data != "" {
		return fmt.Sprintf("%s: %s (code=%d, data=%s)", e.Method, e.Message, e.Code, e.Data)
	}
	return fmt.Sprintf("%s: %s (code=%d)", e.Method, e.Message, e.Code)
}

var acpSessionUnusableRe = regexp.MustCompile(
	`(no such|unknown|invalid|expired|unrecogni[sz]ed|nonexistent|missing)\s+(session|conversation|thread)` +
		`|no\s+(session|conversation|thread)\s+found` +
		`|(session|conversation|thread)(\s+(id|identifier))?(\s+"?[\w-]+"?)?\s+(is\s+)?(not found|does not exist|doesn't exist|no longer exists|expired|invalid|unknown|unrecogni[sz]ed)`)

var acpSessionRequestComplaintRe = regexp.MustCompile(
	`(no such|unknown|invalid|expired|unrecogni[sz]ed|nonexistent|missing)\s+(session|conversation|thread)\s+(params?|parameters?|request|requests|config|configuration|option|options|capability|capabilities|mode|setup)`)

func sessionNotFoundWording(text string) bool {
	return strings.Contains(text, "session not found") ||
		strings.Contains(text, "no session found") ||
		strings.Contains(text, "unknown session")
}

// IsResumeRejected reports whether an error returned by session/load or
// session/resume indicates the runtime refused or does not support restoring
// the requested session ID (and can therefore safely fall back to session/new),
// as opposed to auth, MCP, or transport failures.
func IsResumeRejected(err error) bool {
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) {
		return false
	}
	// Method not found (-32601) or ZCode session unavailable (-32004) on resume
	// means the runtime cannot restore the session and must start a fresh one.
	if rpcErr.Code == -32601 || rpcErr.Code == -32004 {
		return true
	}
	text := strings.ToLower(rpcErr.Message + " " + rpcErr.Data)
	text = acpSessionRequestComplaintRe.ReplaceAllString(text, " ")
	return sessionNotFoundWording(text) || acpSessionUnusableRe.MatchString(text)
}
