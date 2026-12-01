package agent

import (
	"path/filepath"

	"baton/server/pkg/agent/sessionmig"
)

// PrepareSessionResume prepares and checks whether sessionID can be resumed for
// an engine of kind in workDir. When relocate is true, transcripts created in a
// previous worktree are copied or retargeted to workDir before hasLocal
// validates the local session directory.
func PrepareSessionResume(
	kind, sessionDir, sessionID, workDir string,
	relocate bool,
	hasLocal func(sessionDir, sessionID, workDir string) bool,
) bool {
	if sessionID == "" {
		return false
	}
	engine, ok := LookupEngine(kind)
	if !ok {
		return false
	}
	if !engine.Capabilities.PrivateSessionStore {
		if relocate && kind == KindClaude && workDir != "" {
			_, _ = sessionmig.EnsureClaudeSession("", sessionID, workDir)
		}
		return true
	}
	checkDir := workDir
	if relocate && sessionDir != "" && workDir != "" {
		ensureFn := sessionmig.EnsurePiSession
		if kind == KindOMP {
			ensureFn = sessionmig.EnsureOMPSession
		}
		if _, rewritten, err := ensureFn(sessionDir, sessionID, workDir); err == nil && rewritten {
			if abs, absErr := filepath.Abs(workDir); absErr == nil {
				if resolved, symErr := filepath.EvalSymlinks(abs); symErr == nil {
					checkDir = resolved
				} else {
					checkDir = abs
				}
			}
		}
	}
	if hasLocal == nil {
		return false
	}
	return hasLocal(sessionDir, sessionID, checkDir)
}
