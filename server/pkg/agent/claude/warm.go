package claude

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/google/uuid"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/agent/runenv"
	"baton/server/pkg/agent/sessionmig"
	"baton/server/pkg/agent/warmpool"
	"baton/server/pkg/protocol"
)

const warmKeyPrefix = "claude:"

// warmEntry implements warmpool.WarmEntry for one persistent Claude Code CLI process.
type warmEntry struct {
	mu          sync.Mutex
	sessionID   string
	fingerprint string
	warmDir     string
	runEnvPath  string
	proc        *cliproc.PersistentProcess
	baseline    *usageBaseline
	pastTokens  []string
}

var _ warmpool.WarmEntry = (*warmEntry)(nil)

func (e *warmEntry) Key() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sessionID == "" {
		return ""
	}
	return warmKeyPrefix + e.sessionID
}

func (e *warmEntry) Fingerprint() string { return e.fingerprint }

func (e *warmEntry) Alive() bool {
	return e.proc != nil && e.proc.Alive()
}

func (e *warmEntry) Close() error {
	if e.proc == nil {
		if e.warmDir != "" {
			_ = os.RemoveAll(e.warmDir)
		}
		return nil
	}
	return e.proc.Close()
}

func (e *warmEntry) recordToken(token string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if token != "" && !slices.Contains(e.pastTokens, token) {
		e.pastTokens = append(e.pastTokens, token)
	}
	return slices.Clone(e.pastTokens)
}

func (a Adapter) startWarm(
	ctx context.Context,
	opts agent.RunOptions,
	baseEnv []string,
	baseSecrets []string,
	servers []protocol.MCPServerConfig,
	redactor *agent.Redactor,
) (agent.Session, error) {
	mappedEffort := ""
	if level := strings.TrimSpace(opts.ThinkingLevel); level != "" && level != "off" {
		ok := false
		mappedEffort, ok = effort[level]
		if !ok {
			return nil, errors.New("invalid argument: unsupported thinking level")
		}
	}

	var mcpJSON []byte
	if len(servers) > 0 {
		var err error
		mcpJSON, err = marshalMCPConfig(servers)
		if err != nil {
			return nil, errors.New(redactor.RedactString(err.Error()))
		}
	}

	effectiveSkills := collectEffectiveSkills(opts.Skills, opts.SkillPaths)
	fingerprint := computeWarmFingerprint(a.binary(), opts, mappedEffort, mcpJSON, effectiveSkills)

	var entry *warmEntry
	if opts.SessionID != "" {
		if cached, ok := opts.WarmPool.Acquire(warmKeyPrefix+opts.SessionID, fingerprint); ok {
			if typed, ok := cached.(*warmEntry); ok {
				entry = typed
			} else {
				_ = cached.Close()
			}
		}
	}

	if entry != nil {
		if err := runenv.WriteAtomic(entry.runEnvPath, buildWarmRunEnvVars(opts.BatonEnv)); err != nil {
			_ = entry.Close()
			return nil, errors.New(redactor.RedactString(err.Error()))
		}
		entry.proc.ResetStderr()
	} else {
		created, err := a.spawnWarmEntry(ctx, opts, baseEnv, redactor, mappedEffort, mcpJSON, effectiveSkills, fingerprint)
		if err != nil {
			return nil, err
		}
		entry = created
	}

	pastTokens := entry.recordToken(opts.BatonEnv.RunToken)
	allSecrets := make([]string, 0, len(baseSecrets)+len(pastTokens)+4)
	allSecrets = append(allSecrets, baseSecrets...)
	allSecrets = append(allSecrets, agent.MCPSecrets(servers)...)
	allSecrets = append(allSecrets, pastTokens...)
	turnRedactor := agent.NewRedactor(allSecrets...)

	return startWarmTurn(ctx, entry, opts, turnRedactor), nil
}

func (a Adapter) spawnWarmEntry(
	ctx context.Context,
	opts agent.RunOptions,
	baseEnv []string,
	redactor *agent.Redactor,
	mappedEffort string,
	mcpJSON []byte,
	effectiveSkills []agent.StagedSkill,
	fingerprint string,
) (*warmEntry, error) {
	if opts.SessionID != "" && opts.WorkDir != "" {
		_, _ = sessionmig.EnsureClaudeSession(opts.EnvVars["CLAUDE_CONFIG_DIR"], opts.SessionID, opts.WorkDir)
	}

	warmDir, err := os.MkdirTemp("", "baton-claude-warm-*")
	if err != nil {
		return nil, errors.New(redactor.RedactString(fmt.Sprintf("create Claude warm dir: %v", err)))
	}
	if err := os.Chmod(warmDir, 0o700); err != nil {
		_ = os.RemoveAll(warmDir)
		return nil, errors.New(redactor.RedactString(err.Error()))
	}

	runEnvPath := filepath.Join(warmDir, "run.env")
	if err := runenv.WriteAtomic(runEnvPath, buildWarmRunEnvVars(opts.BatonEnv)); err != nil {
		_ = os.RemoveAll(warmDir)
		return nil, errors.New(redactor.RedactString(err.Error()))
	}

	args := []string{
		"-p", "--output-format", "stream-json", "--verbose",
		"--input-format", "stream-json", "--replay-user-messages",
		"--permission-mode", "bypassPermissions",
	}
	if mappedEffort != "" {
		args = append(args, "--effort", mappedEffort)
	}
	if model := cliModel(opts.Model); model != "" {
		args = append(args, "--model", model)
	}
	if opts.SystemPrompt != "" {
		args = append(args, "--append-system-prompt", redactor.RedactString(opts.SystemPrompt))
	}
	if opts.SessionID != "" {
		args = append(args, "--resume", opts.SessionID)
	}

	if len(effectiveSkills) > 0 {
		pluginDir := filepath.Join(warmDir, "baton-run-plugin")
		if err := populateRunSkillPlugin(pluginDir, effectiveSkills); err != nil {
			_ = os.RemoveAll(warmDir)
			return nil, errors.New(redactor.RedactString(err.Error()))
		}
		args = append(args, "--plugin-dir", pluginDir)
	}
	for _, plugin := range opts.Plugins {
		if dir := strings.TrimSpace(plugin.DirPath); dir != "" {
			args = append(args, "--plugin-dir", dir)
		}
	}
	if len(mcpJSON) > 0 {
		mcpPath := filepath.Join(warmDir, "mcp.json")
		if err := os.WriteFile(mcpPath, mcpJSON, 0o600); err != nil {
			_ = os.RemoveAll(warmDir)
			return nil, errors.New(redactor.RedactString(err.Error()))
		}
		args = append(args, "--mcp-config", mcpPath)
	}
	args = append(args, opts.CustomArgs...)

	childEnv := slices.Clone(baseEnv)
	childEnv = append(childEnv, "BATON_RUN_ENV_FILE="+runEnvPath)

	proc, err := cliproc.StartPersistent(cliproc.PersistentSpec{Context: ctx,
		Name:            runName,
		Binary:          a.binary(),
		Args:            args,
		Env:             childEnv,
		Dir:             opts.WorkDir,
		InitialRedactor: redactor,
		Cleanup:         func() { _ = os.RemoveAll(warmDir) },
	})
	if err != nil {
		return nil, err
	}

	return &warmEntry{
		fingerprint: fingerprint,
		warmDir:     warmDir,
		runEnvPath:  runEnvPath,
		proc:        proc,
		baseline:    &usageBaseline{models: make(map[string]modelUsage)},
	}, nil
}

func buildWarmRunEnvVars(b agent.BatonRunEnv) map[string]string {
	chief := ""
	if b.IsChiefOfStaff {
		chief = "1"
	}
	vars := map[string]string{
		"BATON_RUN_TOKEN":    b.RunToken,
		"BATON_RUN_ID":       b.RunID,
		"BATON_API_URL":      b.APIURL,
		"BATON_SERVER_URL":   b.APIURL,
		"BATON_WORKSPACE_ID": b.WorkspaceID,
		"BATON_AGENT_ID":     b.AgentID,
		"BATON_ISSUE_ID":     b.IssueID,
		"BATON_CHAT_ID":      b.ChatID,
		"BATON_RUN_SCOPE":    b.Scope,
		"BATON_IS_CHIEF":     chief,
	}
	if b.CLIPath != "" {
		vars["BATON_CLI"] = b.CLIPath
	}
	return vars
}

func computeWarmFingerprint(
	binary string,
	opts agent.RunOptions,
	mappedEffort string,
	mcpJSON []byte,
	effectiveSkills []agent.StagedSkill,
) string {
	h := sha256.New()
	writeField := func(s string) {
		_, _ = fmt.Fprintf(h, "%d:%s|", len(s), s)
	}
	writeBytes := func(b []byte) {
		_, _ = fmt.Fprintf(h, "%d:", len(b))
		_, _ = h.Write(b)
		_, _ = h.Write([]byte{'|'})
	}

	workDir := strings.TrimSpace(opts.WorkDir)
	if workDir != "" {
		if abs, err := filepath.Abs(workDir); err == nil {
			if real, symErr := filepath.EvalSymlinks(abs); symErr == nil {
				workDir = real
			} else {
				workDir = abs
			}
		}
	}

	writeField(binary)
	writeField(workDir)
	writeField(cliModel(opts.Model))
	writeField(mappedEffort)
	writeField(opts.SystemPrompt)
	writeBytes(mcpJSON)

	writeField(fmt.Sprintf("skills:%d", len(effectiveSkills)))
	for _, s := range effectiveSkills {
		writeField(s.Name)
		writeField(s.Description)
		writeField(s.DirPath)
		if info, err := os.Stat(s.DirPath); err == nil {
			skillFile := s.DirPath
			if info.IsDir() {
				skillFile = filepath.Join(s.DirPath, "SKILL.md")
			}
			if data, readErr := os.ReadFile(skillFile); readErr == nil {
				sum := sha256.Sum256(data)
				writeBytes(sum[:])
			}
		}
	}

	writeField(fmt.Sprintf("plugins:%d", len(opts.Plugins)))
	for _, p := range opts.Plugins {
		writeField(strings.TrimSpace(p.DirPath))
	}

	envKeys := make([]string, 0, len(opts.EnvVars))
	for k := range opts.EnvVars {
		envKeys = append(envKeys, k)
	}
	slices.Sort(envKeys)
	writeField(fmt.Sprintf("env:%d", len(envKeys)))
	for _, k := range envKeys {
		writeField(k)
		writeField(opts.EnvVars[k])
	}

	writeField(fmt.Sprintf("args:%d", len(opts.CustomArgs)))
	for _, arg := range opts.CustomArgs {
		writeField(arg)
	}

	return hex.EncodeToString(h.Sum(nil))
}

// warmSession drives a single turn on a warmEntry while keeping stdin open
// across turns when the turn completes cleanly.
type warmSession struct {
	agent.Session

	entry    *warmEntry
	turn     *cliproc.Turn
	promptID string

	ready       chan struct{}
	readyOnce   sync.Once
	settled     chan struct{}
	settledOnce sync.Once
	turnDone    chan struct{}
	turnDoneOne sync.Once
	turnAbort   chan struct{}
	abortOnce   sync.Once
	exited      chan struct{}
	exitedOnce  sync.Once

	mu        sync.Mutex
	phase     inputPhase
	cancelled bool
	tainted   bool
	turnOpen  bool
	pending   map[string]*pendingInput
	used      map[string]bool
}

var (
	_ agent.SteerableSession = (*warmSession)(nil)
	_ agent.DeferredSteerAck = (*warmSession)(nil)
)

func startWarmTurn(
	parent context.Context,
	entry *warmEntry,
	opts agent.RunOptions,
	redactor *agent.Redactor,
) agent.Session {
	ws := &warmSession{
		entry:     entry,
		promptID:  uuid.NewString(),
		ready:     make(chan struct{}),
		settled:   make(chan struct{}),
		turnDone:  make(chan struct{}),
		turnAbort: make(chan struct{}),
		exited:    make(chan struct{}),
		turnOpen:  true,
		pending:   make(map[string]*pendingInput),
		used:      make(map[string]bool),
	}

	entry.mu.Lock()
	baseCopy := entry.baseline.clone()
	initialSessionID := entry.sessionID
	entry.mu.Unlock()

	turn := cliproc.NewTurn(parent, opts.Timeout, redactor, ws.onCancel)
	ws.turn = turn
	ws.Session = turn.Session()

	p := &parser{
		steer:    ws,
		baseline: baseCopy,
	}
	if initialSessionID != "" {
		turn.Emitter().SessionID(initialSessionID)
	}

	entry.proc.SetTurnHandlers(
		func(line []byte) { p.Line(turn.Emitter(), line) },
		ws.inputBroken,
	)

	go func() {
		if _, err := ws.writeLine(turn.Context(), userLine(ws.promptID, opts.Prompt)); err != nil {
			ws.markTainted()
			ws.abortOnce.Do(func() { close(ws.turnAbort) })
		}
	}()

	go ws.supervise(opts.WarmPool, opts.WarmHold, p, redactor)
	return ws
}

func (s *warmSession) supervise(pool *warmpool.Pool, hold *warmpool.Hold, p *parser, redactor *agent.Redactor) {
	completedTurn := false
	select {
	case <-s.turnDone:
		completedTurn = true
	case <-s.turnAbort:
	case <-s.entry.proc.Exited():
	case <-s.turn.Context().Done():
	}

	ctxErr := s.turn.Context().Err()
	cancelled := s.isCancelled()

	if !completedTurn {
		// Unblock any pending Emitter channel send before detaching the stdout handler.
		s.turn.Cancel()
	}
	s.entry.proc.SetTurnHandlers(nil, nil)

	s.mu.Lock()
	s.phase = inputClosed
	tainted := s.tainted
	s.mu.Unlock()

	s.exitedOnce.Do(func() { close(s.exited) })
	s.markReady()
	s.markSettled()

	var waitErr error
	var stderr string
	if !s.entry.proc.Alive() {
		select {
		case <-s.entry.proc.Exited():
			waitErr = s.entry.proc.WaitErr()
		default:
		}
		stderr = s.entry.proc.Stderr(redactor)
	} else if p.result == nil {
		stderr = s.entry.proc.Stderr(redactor)
	}

	verdict := p.Verdict(s.turn.Emitter(), waitErr, stderr)
	capturedSessionID := s.turn.Emitter().CurrentSessionID()
	cleanSuccess := completedTurn &&
		ctxErr == nil &&
		!cancelled &&
		!tainted &&
		!verdict.Cancelled &&
		verdict.Failure == "" &&
		capturedSessionID != "" &&
		s.entry.Alive()

	if cleanSuccess {
		s.entry.mu.Lock()
		s.entry.sessionID = capturedSessionID
		s.entry.baseline.advance(p.result)
		s.entry.mu.Unlock()
		// Scrub active run token while parked idle so background tools fail closed between turns.
		_ = runenv.WriteAtomic(s.entry.runEnvPath, map[string]string{"BATON_RUN_TOKEN": ""})
		if hold != nil {
			hold.Stage(s.entry)
		} else if pool == nil || !pool.Put(s.entry) {
			_ = s.entry.Close()
		}
	} else {
		_ = s.entry.Close()
	}

	s.turn.Complete(runName, p, waitErr, ctxErr, cancelled, stderr)
}

func (s *warmSession) Ready() <-chan struct{}   { return s.ready }
func (s *warmSession) Settled() <-chan struct{} { return s.settled }
func (s *warmSession) AcksSteerOnTakeUp() bool  { return true }

func (s *warmSession) IsSteerable() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.phase == inputRunning
}

func (s *warmSession) onCancel() {
	s.mu.Lock()
	s.cancelled = true
	if s.phase == inputStarting || s.phase == inputRunning {
		s.phase = inputSettling
	}
	s.mu.Unlock()
	s.markReady()
	s.markSettled()
}

func (s *warmSession) isCancelled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cancelled
}

func (s *warmSession) markTainted() {
	s.mu.Lock()
	s.tainted = true
	s.mu.Unlock()
}

func (s *warmSession) Steer(ctx context.Context, inputID, message string) (agent.SteerOutcome, error) {
	if inputID == "" {
		return agent.SteerFailed, errors.New("steer input ID is required")
	}
	if err := ctx.Err(); err != nil {
		return agent.SteerFailed, err
	}
	id := messageID(inputID)
	input := &pendingInput{replayed: make(chan struct{}), withdrawal: make(chan withdrawal, 1)}

	s.mu.Lock()
	var refusal error
	switch {
	case s.cancelled:
		refusal = errCancelled
	case s.phase == inputStarting:
		refusal = errNotReady
	case s.phase != inputRunning:
		refusal = errSettled
	case s.used[id]:
		refusal = errors.New("steer input ID was already used in this session")
	}
	if refusal != nil {
		s.mu.Unlock()
		return agent.SteerFailed, refusal
	}
	s.used[id] = true
	s.pending[id] = input
	s.mu.Unlock()
	defer s.release(id)

	if written, err := s.writeLine(ctx, userLine(id, inputPreface+message)); err != nil {
		if written == 0 {
			return agent.SteerFailed, fmt.Errorf("write input: %w", err)
		}
		s.markTainted()
		return agent.SteerUncertain, fmt.Errorf("write input: %w", err)
	}
	select {
	case <-input.replayed:
		return agent.SteerDelivered, nil
	case <-s.exited:
		outcome, err := input.unconfirmed(errExited)
		if outcome == agent.SteerUncertain {
			s.markTainted()
		}
		return outcome, err
	case <-ctx.Done():
		outcome, err := s.withdraw(id, input)
		if outcome == agent.SteerUncertain {
			s.markTainted()
		}
		return outcome, err
	}
}

func (s *warmSession) withdraw(id string, input *pendingInput) (agent.SteerOutcome, error) {
	ctx, cancel := context.WithTimeout(context.Background(), withdrawWait)
	defer cancel()
	request := withdrawLine{
		Type:      "control_request",
		RequestID: withdrawPrefix + id,
		Request:   withdrawRequest{Subtype: "cancel_async_message", MessageUUID: id},
	}
	if _, err := s.writeLine(ctx, request); err != nil {
		return input.unconfirmed(errUnconfirmed)
	}
	answers := input.withdrawal
	for {
		select {
		case <-input.replayed:
			return agent.SteerDelivered, nil
		case answer := <-answers:
			switch answer {
			case withdrawn:
				return agent.SteerFailed, errWithdrawn
			case alreadyTaken:
				answers = nil
			default:
				return input.unconfirmed(errUnconfirmed)
			}
		case <-s.exited:
			return input.unconfirmed(errExited)
		case <-ctx.Done():
			return input.unconfirmed(errUnconfirmed)
		}
	}
}

func (s *warmSession) release(id string) {
	s.mu.Lock()
	delete(s.pending, id)
	settle := s.settleLocked()
	s.mu.Unlock()
	if settle {
		s.finishTurnInput()
	}
}

func (s *warmSession) settleLocked() bool {
	if s.phase != inputRunning || s.turnOpen || len(s.pending) > 0 {
		return false
	}
	s.phase = inputSettling
	return true
}

func (s *warmSession) finishTurnInput() {
	s.markSettled()
	s.turnDoneOne.Do(func() { close(s.turnDone) })
}

func (s *warmSession) replayed(id string) {
	s.mu.Lock()
	s.turnOpen = true
	started := id == s.promptID && s.phase == inputStarting
	if started {
		s.phase = inputRunning
	}
	if input := s.pending[id]; input != nil {
		input.replayOnce.Do(func() { close(input.replayed) })
	}
	s.mu.Unlock()
	if started {
		s.markReady()
	}
}

func (s *warmSession) turnEnded() {
	s.mu.Lock()
	s.turnOpen = false
	settle := s.settleLocked()
	if s.phase == inputStarting {
		s.phase = inputSettling
		settle = true
	}
	s.mu.Unlock()
	if settle {
		s.finishTurnInput()
	}
	s.markReady()
}

func (s *warmSession) withdrawalAnswered(requestID string, answer withdrawal) {
	id, ok := strings.CutPrefix(requestID, withdrawPrefix)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if input := s.pending[id]; input != nil {
		select {
		case input.withdrawal <- answer:
		default:
		}
	}
}

func (s *warmSession) markReady()   { s.readyOnce.Do(func() { close(s.ready) }) }
func (s *warmSession) markSettled() { s.settledOnce.Do(func() { close(s.settled) }) }

func (s *warmSession) writeLine(ctx context.Context, value any) (int, error) {
	n, err := s.entry.proc.Stdin().WriteJSON(ctx, value)
	if errors.Is(err, cliproc.ErrStdinDone) {
		return n, errExited
	}
	return n, err
}

func (s *warmSession) inputBroken() {
	s.mu.Lock()
	s.tainted = true
	if s.phase == inputStarting || s.phase == inputRunning {
		s.phase = inputSettling
	}
	s.mu.Unlock()
	s.markReady()
	s.markSettled()
	s.abortOnce.Do(func() { close(s.turnAbort) })
}
