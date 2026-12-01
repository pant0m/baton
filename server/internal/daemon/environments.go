package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

const (
	maxEnvironmentSpecFileBytes = 256 << 10
	maxEnvironmentLogBytes      = 64 << 10
	maxEnvironmentExcerptBytes  = 4 << 10
	envStopGracePeriod          = 2 * time.Second
)

var (
	envSpecNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	envSpecKindPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

	errEnvInvalidPath = errors.New("invalid environment directory path")
	errEnvForbidden   = errors.New("environment path escapes workdir")
	errEnvNotFound    = errors.New("environment not found")
)

type envLogBuffer struct {
	mu        sync.Mutex
	buf       []byte
	truncated bool
}

func newEnvLogBuffer() *envLogBuffer {
	return &envLogBuffer{
		buf: make([]byte, 0, 4096),
	}
}

func (b *envLogBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if n == 0 {
		return 0, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if n >= maxEnvironmentLogBytes {
		b.buf = append(b.buf[:0], p[n-maxEnvironmentLogBytes:]...)
		b.truncated = true
		return n, nil
	}
	if len(b.buf)+n > maxEnvironmentLogBytes {
		drop := len(b.buf) + n - maxEnvironmentLogBytes
		copy(b.buf, b.buf[drop:])
		b.buf = b.buf[:len(b.buf)-drop]
		b.truncated = true
	}
	b.buf = append(b.buf, p...)
	return n, nil
}

func (b *envLogBuffer) Snapshot(redactor *agent.Redactor) (string, bool) {
	b.mu.Lock()
	raw := bytes.Clone(b.buf)
	truncated := b.truncated
	b.mu.Unlock()
	return sanitizeEnvLogBytes(raw, truncated, redactor), truncated
}

func (b *envLogBuffer) Excerpt(redactor *agent.Redactor) string {
	b.mu.Lock()
	raw := bytes.Clone(b.buf)
	b.mu.Unlock()
	trimmed := false
	if len(raw) > maxEnvironmentExcerptBytes {
		raw = raw[len(raw)-maxEnvironmentExcerptBytes:]
		trimmed = true
	}
	return sanitizeEnvLogBytes(raw, trimmed, redactor)
}

func sanitizeEnvLogBytes(raw []byte, trimmedHead bool, redactor *agent.Redactor) string {
	if len(raw) == 0 {
		return ""
	}
	if trimmedHead {
		for len(raw) > 0 && !utf8.RuneStart(raw[0]) {
			raw = raw[1:]
		}
	}
	text := strings.ToValidUTF8(strings.ReplaceAll(string(raw), "\x00", ""), "\uFFFD")
	if redactor != nil {
		text = redactor.RedactString(text)
	}
	return text
}

// ParseEnvironmentSpecs parses a `.baton/environments.toml` document declaring
// `[environments.<name>]` sections.
func ParseEnvironmentSpecs(data []byte) ([]protocol.DeclaredEnvironmentSpec, error) {
	if len(data) > maxEnvironmentSpecFileBytes {
		return nil, errors.New("environments.toml exceeds maximum size")
	}
	content := strings.TrimPrefix(string(data), "\uFEFF")
	if strings.ContainsRune(content, 0) {
		return nil, errors.New("environments.toml contains null bytes")
	}
	content = strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(content, "\n")

	var specs []protocol.DeclaredEnvironmentSpec
	indexByName := make(map[string]int)
	currentIdx := -1
	inOtherSection := false

	for lineIdx := 0; lineIdx < len(lines); lineIdx++ {
		line := strings.TrimSpace(stripTOMLComment(lines[lineIdx]))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			if !strings.HasSuffix(line, "]") || strings.HasPrefix(line, "[[") {
				return nil, fmt.Errorf("line %d: invalid section header", lineIdx+1)
			}
			header := strings.TrimSpace(line[1 : len(line)-1])
			name, isEnv, err := parseEnvironmentSectionHeader(header)
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", lineIdx+1, err)
			}
			if !isEnv {
				inOtherSection = true
				currentIdx = -1
				continue
			}
			inOtherSection = false
			if _, exists := indexByName[name]; exists {
				return nil, fmt.Errorf("line %d: duplicate environment %q", lineIdx+1, name)
			}
			indexByName[name] = len(specs)
			currentIdx = len(specs)
			specs = append(specs, protocol.DeclaredEnvironmentSpec{
				Name: name,
				Kind: "web",
			})
			continue
		}
		if inOtherSection {
			continue
		}
		if currentIdx < 0 {
			return nil, fmt.Errorf("line %d: key-value outside [environments.<name>] section", lineIdx+1)
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			return nil, fmt.Errorf("line %d: expected key = value", lineIdx+1)
		}
		key := strings.TrimSpace(line[:eq])
		rawVal := strings.TrimSpace(lines[lineIdx])
		rawEq := strings.IndexByte(rawVal, '=')
		valPart := strings.TrimSpace(rawVal[rawEq+1:])

		var strVal string
		var intVal int
		var err error

		switch key {
		case "label", "kind", "command", "cwd", "url":
			strVal, lineIdx, err = parseTOMLStringValue(valPart, lines, lineIdx)
			if err != nil {
				return nil, fmt.Errorf("line %d (%s): %w", lineIdx+1, key, err)
			}
		case "port":
			cleanPort := strings.TrimSpace(stripTOMLComment(valPart))
			cleanPort = strings.ReplaceAll(cleanPort, "_", "")
			intVal, err = strconv.Atoi(cleanPort)
			if err != nil || intVal < 0 || intVal > 65535 {
				return nil, fmt.Errorf("line %d: port must be an integer between 0 and 65535", lineIdx+1)
			}
		default:
			// Skip unknown string/scalar value gracefully if well-formed.
			if strings.HasPrefix(valPart, "\"") || strings.HasPrefix(valPart, "'") {
				_, lineIdx, err = parseTOMLStringValue(valPart, lines, lineIdx)
				if err != nil {
					return nil, fmt.Errorf("line %d (%s): %w", lineIdx+1, key, err)
				}
			}
			continue
		}

		spec := &specs[currentIdx]
		switch key {
		case "label":
			spec.Label = strings.TrimSpace(strVal)
		case "kind":
			k := strings.ToLower(strings.TrimSpace(strVal))
			if k == "" {
				k = "web"
			}
			if !envSpecKindPattern.MatchString(k) {
				return nil, fmt.Errorf("line %d: invalid environment kind %q", lineIdx+1, strVal)
			}
			spec.Kind = k
		case "command":
			spec.Command = strings.TrimSpace(strVal)
		case "cwd":
			spec.Cwd = strings.TrimSpace(strVal)
		case "port":
			spec.Port = intVal
		case "url":
			spec.URL = strings.TrimSpace(strVal)
		}
	}

	for _, s := range specs {
		if strings.TrimSpace(s.Command) == "" {
			return nil, fmt.Errorf("environment %q is missing a non-empty command", s.Name)
		}
	}
	if specs == nil {
		specs = []protocol.DeclaredEnvironmentSpec{}
	}
	return specs, nil
}

func parseEnvironmentSectionHeader(header string) (name string, isEnv bool, err error) {
	const prefix = "environments."
	if !strings.HasPrefix(header, prefix) {
		return "", false, nil
	}
	rest := strings.TrimSpace(header[len(prefix):])
	if rest == "" {
		return "", false, errors.New("missing environment name")
	}
	if (strings.HasPrefix(rest, "\"") && strings.HasSuffix(rest, "\"") && len(rest) >= 2) ||
		(strings.HasPrefix(rest, "'") && strings.HasSuffix(rest, "'") && len(rest) >= 2) {
		rest = rest[1 : len(rest)-1]
	}
	if !envSpecNamePattern.MatchString(rest) {
		return "", false, fmt.Errorf("invalid environment name %q", rest)
	}
	return rest, true, nil
}

func stripTOMLComment(s string) string {
	var inDouble, inSingle, escaped bool
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			escaped = false
			continue
		}
		if inDouble {
			if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inDouble = false
			}
			continue
		}
		if inSingle {
			if ch == '\'' {
				inSingle = false
			}
			continue
		}
		switch ch {
		case '"':
			inDouble = true
		case '\'':
			inSingle = true
		case '#':
			return s[:i]
		}
	}
	return s
}

func parseTOMLStringValue(valPart string, lines []string, lineIdx int) (string, int, error) {
	if strings.HasPrefix(valPart, `"""`) {
		rest := valPart[3:]
		var b strings.Builder
		for {
			if end := strings.Index(rest, `"""`); end >= 0 {
				b.WriteString(rest[:end])
				tail := strings.TrimSpace(stripTOMLComment(rest[end+3:]))
				if tail != "" {
					return "", lineIdx, errors.New("unexpected trailing tokens after multiline string")
				}
				out, err := unescapeTOMLBasic(strings.TrimPrefix(b.String(), "\n"))
				return out, lineIdx, err
			}
			b.WriteString(rest)
			b.WriteByte('\n')
			lineIdx++
			if lineIdx >= len(lines) {
				return "", lineIdx - 1, errors.New("unterminated multiline string")
			}
			rest = lines[lineIdx]
		}
	}
	if strings.HasPrefix(valPart, `'''`) {
		rest := valPart[3:]
		var b strings.Builder
		for {
			if end := strings.Index(rest, `'''`); end >= 0 {
				b.WriteString(rest[:end])
				tail := strings.TrimSpace(stripTOMLComment(rest[end+3:]))
				if tail != "" {
					return "", lineIdx, errors.New("unexpected trailing tokens after multiline literal string")
				}
				return strings.TrimPrefix(b.String(), "\n"), lineIdx, nil
			}
			b.WriteString(rest)
			b.WriteByte('\n')
			lineIdx++
			if lineIdx >= len(lines) {
				return "", lineIdx - 1, errors.New("unterminated multiline literal string")
			}
			rest = lines[lineIdx]
		}
	}
	cleaned := strings.TrimSpace(stripTOMLComment(valPart))
	if strings.HasPrefix(cleaned, `"`) {
		if len(cleaned) < 2 || !strings.HasSuffix(cleaned, `"`) {
			return "", lineIdx, errors.New("unterminated quoted string")
		}
		out, err := unescapeTOMLBasic(cleaned[1 : len(cleaned)-1])
		return out, lineIdx, err
	}
	if strings.HasPrefix(cleaned, `'`) {
		if len(cleaned) < 2 || !strings.HasSuffix(cleaned, `'`) {
			return "", lineIdx, errors.New("unterminated literal string")
		}
		return cleaned[1 : len(cleaned)-1], lineIdx, nil
	}
	return "", lineIdx, errors.New("expected quoted string")
}

func unescapeTOMLBasic(s string) (string, error) {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch != '\\' {
			if ch == '"' {
				return "", errors.New("unescaped quote inside string")
			}
			b.WriteByte(ch)
			continue
		}
		i++
		if i >= len(s) {
			return "", errors.New("dangling escape sequence")
		}
		switch s[i] {
		case 'b':
			b.WriteByte('\b')
		case 't':
			b.WriteByte('\t')
		case 'n':
			b.WriteByte('\n')
		case 'f':
			b.WriteByte('\f')
		case 'r':
			b.WriteByte('\r')
		case '"':
			b.WriteByte('"')
		case '\\':
			b.WriteByte('\\')
		case 'u':
			if i+4 >= len(s) {
				return "", errors.New("short unicode escape")
			}
			code, err := strconv.ParseUint(s[i+1:i+5], 16, 32)
			if err != nil {
				return "", errors.New("invalid unicode escape")
			}
			b.WriteRune(rune(code))
			i += 4
		default:
			return "", fmt.Errorf("unsupported escape \\%c", s[i])
		}
	}
	return b.String(), nil
}

// LoadWorkdirEnvironmentSpecs reads `.baton/environments.toml` from a verified workdir.
// Missing `.baton/environments.toml` returns an empty slice and nil error.
func LoadWorkdirEnvironmentSpecs(workdir string) ([]protocol.DeclaredEnvironmentSpec, error) {
	batonDir := filepath.Join(workdir, ".baton")
	dirInfo, err := os.Lstat(batonDir)
	if errors.Is(err, os.ErrNotExist) {
		return []protocol.DeclaredEnvironmentSpec{}, nil
	}
	if err != nil {
		return nil, err
	}
	if dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
		return nil, errEnvForbidden
	}
	specPath := filepath.Join(batonDir, "environments.toml")
	fileInfo, err := os.Lstat(specPath)
	if errors.Is(err, os.ErrNotExist) {
		return []protocol.DeclaredEnvironmentSpec{}, nil
	}
	if err != nil {
		return nil, err
	}
	if fileInfo.Mode()&os.ModeSymlink != 0 || !fileInfo.Mode().IsRegular() {
		return nil, errEnvForbidden
	}
	if fileInfo.Size() > maxEnvironmentSpecFileBytes {
		return nil, errors.New("environments.toml exceeds size limit")
	}
	f, err := os.Open(specPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxEnvironmentSpecFileBytes+1))
	if err != nil {
		return nil, err
	}
	return ParseEnvironmentSpecs(raw)
}

func resolveSafeEnvironmentCwd(rootDir, rawCwd string) (string, error) {
	realRoot, err := filepath.EvalSymlinks(rootDir)
	if err != nil {
		return "", errEnvInvalidPath
	}
	realRoot = filepath.Clean(realRoot)
	info, err := os.Stat(realRoot)
	if err != nil || !info.IsDir() {
		return "", errEnvInvalidPath
	}
	trimmed := strings.TrimSpace(rawCwd)
	if trimmed == "" || trimmed == "." {
		return realRoot, nil
	}
	if strings.ContainsRune(trimmed, 0) {
		return "", errEnvForbidden
	}
	for part := range strings.SplitSeq(filepath.ToSlash(trimmed), "/") {
		if part == ".." {
			return "", errEnvForbidden
		}
	}
	var candidate string
	if filepath.IsAbs(trimmed) {
		cleaned := filepath.Clean(trimmed)
		if _, ok := within(realRoot, cleaned); !ok {
			return "", errEnvForbidden
		}
		candidate = cleaned
	} else {
		candidate = filepath.Join(realRoot, trimmed)
	}
	realCwd, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", errEnvInvalidPath
	}
	realCwd = filepath.Clean(realCwd)
	cwdInfo, err := os.Stat(realCwd)
	if err != nil || !cwdInfo.IsDir() {
		return "", errEnvInvalidPath
	}
	if _, ok := within(realRoot, realCwd); !ok {
		return "", errEnvForbidden
	}
	return realCwd, nil
}

func resolveIssueEnvironmentRoot(cfg Config, issueID uuid.UUID, projectID *uuid.UUID, requestedWorkDir string) (string, error) {
	if cfg.DataDir != "" && projectID != nil && *projectID != uuid.Nil && issueID != uuid.Nil {
		wtBase, err := canonicalPath(filepath.Join(cfg.DataDir, "worktrees"))
		if err == nil {
			for _, candidate := range []string{
				filepath.Join(wtBase, projectID.String(), issueID.String(), localWorktreeDirName),
				filepath.Join(wtBase, projectID.String(), issueID.String()),
			} {
				info, statErr := os.Lstat(candidate)
				if statErr != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
					continue
				}
				realCand, evalErr := filepath.EvalSymlinks(candidate)
				if evalErr != nil {
					continue
				}
				if _, ok := within(wtBase, realCand); !ok {
					continue
				}
				if strings.TrimSpace(requestedWorkDir) == "" {
					return realCand, nil
				}
				if _, tomlErr := os.Lstat(filepath.Join(realCand, ".baton", "environments.toml")); tomlErr == nil {
					return realCand, nil
				}
			}
		}
	}

	reqPath := strings.TrimSpace(requestedWorkDir)
	if reqPath != "" {
		if strings.ContainsRune(reqPath, 0) {
			return "", errEnvInvalidPath
		}
		for part := range strings.SplitSeq(filepath.ToSlash(reqPath), "/") {
			if part == ".." {
				return "", errEnvForbidden
			}
		}
		realReq, err := filepath.EvalSymlinks(reqPath)
		if err != nil {
			return "", errEnvInvalidPath
		}
		realReq = filepath.Clean(realReq)
		info, err := os.Stat(realReq)
		if err != nil || !info.IsDir() {
			return "", errEnvInvalidPath
		}
		if cfg.DataDir != "" {
			if wtBase, wtErr := canonicalPath(filepath.Join(cfg.DataDir, "worktrees")); wtErr == nil {
				if _, insideWT := within(wtBase, realReq); insideWT {
					return realReq, nil
				}
			}
			for _, blocked := range []string{"repos", "run-skills", "run-plugins", "chats"} {
				if managed, mErr := canonicalPath(filepath.Join(cfg.DataDir, blocked)); mErr == nil {
					if insideManagedDirectory(managed, realReq) {
						return "", errEnvForbidden
					}
				}
			}
		}
		if cfg.BrowseRoot != "" {
			browseBase, err := filepath.EvalSymlinks(cfg.BrowseRoot)
			if err != nil {
				return "", errEnvInvalidPath
			}
			if _, ok := within(browseBase, realReq); ok {
				return realReq, nil
			}
		}
		return "", errEnvForbidden
	}

	if cfg.DataDir != "" && issueID != uuid.Nil {
		scratchBase, err := canonicalPath(filepath.Join(cfg.DataDir, "scratch"))
		if err == nil {
			candidate := filepath.Join(scratchBase, issueID.String())
			if info, statErr := os.Lstat(candidate); statErr == nil && info.Mode()&os.ModeSymlink == 0 && info.IsDir() {
				if realCand, evalErr := filepath.EvalSymlinks(candidate); evalErr == nil {
					if _, ok := within(scratchBase, realCand); ok {
						return realCand, nil
					}
				}
			}
		}
	}
	return "", errEnvInvalidPath
}

type envInstanceKey struct {
	issueID  uuid.UUID
	localKey string
}

type managedEnvironment struct {
	mu         sync.Mutex
	issueID    uuid.UUID
	runtimeID  uuid.UUID
	generation int64
	localKey   string
	spec       protocol.DeclaredEnvironmentSpec
	rootDir    string
	cwd        string
	port       int
	url        string
	state      string
	detail     string
	startedAt  *time.Time
	endedAt    *time.Time
	stopping   bool
	proc       *os.Process
	done       chan struct{}
	logs       *envLogBuffer
}

func (e *managedEnvironment) snapshotLocked(redactor *agent.Redactor) protocol.IssueEnvironmentSnapshot {
	label := e.spec.Label
	if label == "" {
		label = e.spec.Name
	}
	kind := e.spec.Kind
	if kind == "" {
		kind = "web"
	}
	var startedCopy, endedCopy *time.Time
	if e.startedAt != nil {
		t := *e.startedAt
		startedCopy = &t
	}
	if e.endedAt != nil {
		t := *e.endedAt
		endedCopy = &t
	}
	var excerpt string
	if e.logs != nil {
		excerpt = e.logs.Excerpt(redactor)
	}
	return protocol.IssueEnvironmentSnapshot{
		IssueID:      e.issueID,
		RuntimeID:    e.runtimeID,
		LocalKey:     e.localKey,
		Name:         e.spec.Name,
		Label:        label,
		Kind:         kind,
		URL:          e.url,
		Port:         e.port,
		State:        e.state,
		Detail:       e.detail,
		LogExcerpt:   excerpt,
		Controllable: true,
		StartedAt:    startedCopy,
		EndedAt:      endedCopy,
	}
}

type EnvironmentReporter func(ctx context.Context, runtimeID uuid.UUID, generation int64, snap protocol.IssueEnvironmentSnapshot)

// EnvironmentManager supervises user-triggered local environments for issues.
// It never auto-starts `.baton/environments.toml` commands during agent runs.
type EnvironmentManager struct {
	mu       sync.Mutex
	entries  map[envInstanceKey]*managedEnvironment
	closed   bool
	redactor *agent.Redactor
	report   EnvironmentReporter
	wg       sync.WaitGroup
}

func NewEnvironmentManager(redactor *agent.Redactor, report EnvironmentReporter) *EnvironmentManager {
	return &EnvironmentManager{
		entries:  make(map[envInstanceKey]*managedEnvironment),
		redactor: redactor,
		report:   report,
	}
}

func (m *EnvironmentManager) ListSpecs(cfg Config, req protocol.EnvironmentListSpecsRequest) ([]protocol.DeclaredEnvironmentSpec, error) {
	rootDir, err := resolveIssueEnvironmentRoot(cfg, req.IssueID, req.ProjectID, req.WorkDir)
	if err != nil {
		if errors.Is(err, errEnvInvalidPath) && strings.TrimSpace(req.WorkDir) == "" {
			return []protocol.DeclaredEnvironmentSpec{}, nil
		}
		return nil, err
	}
	return LoadWorkdirEnvironmentSpecs(rootDir)
}

func (m *EnvironmentManager) Control(
	ctx context.Context,
	cfg Config,
	runtimeID uuid.UUID,
	generation int64,
	req protocol.EnvironmentControlRequest,
) (protocol.IssueEnvironmentSnapshot, error) {
	if req.IssueID == uuid.Nil {
		return protocol.IssueEnvironmentSnapshot{}, errors.New("issue_id is required")
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action != "start" && action != "stop" && action != "restart" {
		return protocol.IssueEnvironmentSnapshot{}, errors.New("action must be start, stop, or restart")
	}
	name := strings.TrimSpace(req.Name)
	localKey := strings.TrimSpace(req.LocalKey)
	if localKey == "" {
		localKey = name
	}
	if name == "" {
		name = localKey
	}
	if localKey == "" {
		return protocol.IssueEnvironmentSnapshot{}, errors.New("environment name is required")
	}

	key := envInstanceKey{issueID: req.IssueID, localKey: localKey}

	if action == "stop" {
		return m.stopEnvironment(key, name, runtimeID)
	}

	rootDir, err := resolveIssueEnvironmentRoot(cfg, req.IssueID, req.ProjectID, req.WorkDir)
	if err != nil {
		return protocol.IssueEnvironmentSnapshot{}, err
	}
	specs, err := LoadWorkdirEnvironmentSpecs(rootDir)
	if err != nil {
		return protocol.IssueEnvironmentSnapshot{}, err
	}
	var matched *protocol.DeclaredEnvironmentSpec
	for i := range specs {
		if specs[i].Name == name || specs[i].Name == localKey {
			matched = &specs[i]
			break
		}
	}
	if matched == nil {
		return protocol.IssueEnvironmentSnapshot{}, errEnvNotFound
	}
	cwd, err := resolveSafeEnvironmentCwd(rootDir, matched.Cwd)
	if err != nil {
		return protocol.IssueEnvironmentSnapshot{}, err
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return protocol.IssueEnvironmentSnapshot{}, errors.New("daemon environment manager is shutting down")
	}
	existing := m.entries[key]
	m.mu.Unlock()

	if existing != nil {
		existing.mu.Lock()
		active := existing.state == "starting" || existing.state == "running"
		if action == "start" && active {
			snap := existing.snapshotLocked(m.redactor)
			existing.mu.Unlock()
			return snap, nil
		}
		existing.mu.Unlock()
		if active {
			_, _ = m.stopEnvironment(key, matched.Name, runtimeID)
		}
	}

	return m.launchEnvironment(ctx, key, *matched, rootDir, cwd, runtimeID, generation)
}

func (m *EnvironmentManager) stopEnvironment(key envInstanceKey, fallbackName string, runtimeID uuid.UUID) (protocol.IssueEnvironmentSnapshot, error) {
	m.mu.Lock()
	entry := m.entries[key]
	m.mu.Unlock()

	now := time.Now().UTC()
	if entry == nil {
		return protocol.IssueEnvironmentSnapshot{
			IssueID:      key.issueID,
			RuntimeID:    runtimeID,
			LocalKey:     key.localKey,
			Name:         fallbackName,
			Label:        fallbackName,
			Kind:         "web",
			State:        "stopped",
			Controllable: true,
			EndedAt:      &now,
		}, nil
	}

	entry.mu.Lock()
	entry.stopping = true
	proc := entry.proc
	done := entry.done
	entry.mu.Unlock()

	if proc != nil && done != nil {
		terminateEnvProcessGroup(proc, envStopGracePeriod, done)
	}

	entry.mu.Lock()
	entry.state = "stopped"
	entry.detail = ""
	if entry.endedAt == nil {
		ended := time.Now().UTC()
		entry.endedAt = &ended
	}
	if runtimeID != uuid.Nil {
		entry.runtimeID = runtimeID
	}
	snap := entry.snapshotLocked(m.redactor)
	entry.mu.Unlock()
	return snap, nil
}

func (m *EnvironmentManager) launchEnvironment(
	ctx context.Context,
	key envInstanceKey,
	spec protocol.DeclaredEnvironmentSpec,
	rootDir, cwd string,
	runtimeID uuid.UUID,
	generation int64,
) (protocol.IssueEnvironmentSnapshot, error) {
	maxAttempts := 1
	if spec.Port == 0 {
		maxAttempts = 3
	}
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if ctx.Err() != nil {
			return protocol.IssueEnvironmentSnapshot{}, ctx.Err()
		}
		port := spec.Port
		if port == 0 {
			allocated, err := allocateFreeLoopbackPort()
			if err != nil {
				return protocol.IssueEnvironmentSnapshot{}, err
			}
			port = allocated
		}
		url := formatEnvironmentURL(spec.URL, port)
		logs := newEnvLogBuffer()
		cmd := exec.Command("/bin/sh", "-c", spec.Command)
		cmd.Dir = cwd
		cmd.Env = buildSanitizedEnvironmentEnv(port)
		cmd.Stdout = logs
		cmd.Stderr = logs
		configureEnvProcessGroup(cmd)

		started := time.Now().UTC()
		if err := cmd.Start(); err != nil {
			lastErr = err
			continue
		}

		done := make(chan struct{})
		entry := &managedEnvironment{
			issueID:    key.issueID,
			runtimeID:  runtimeID,
			generation: generation,
			localKey:   key.localKey,
			spec:       spec,
			rootDir:    rootDir,
			cwd:        cwd,
			port:       port,
			url:        url,
			state:      "starting",
			startedAt:  &started,
			proc:       cmd.Process,
			done:       done,
			logs:       logs,
		}

		waitErrCh := make(chan error, 1)
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			waitErr := cmd.Wait()
			waitErrCh <- waitErr
			close(done)
		}()

		// Give dynamic-port launches a brief window to detect immediate port-bind collisions
		// or fast readiness on 127.0.0.1:<port>.
		initialTimer := time.NewTimer(150 * time.Millisecond)
		select {
		case waitErr := <-waitErrCh:
			initialTimer.Stop()
			if spec.Port == 0 && attempt+1 < maxAttempts {
				lastErr = waitErr
				continue
			}
			ended := time.Now().UTC()
			entry.mu.Lock()
			entry.state = "exited"
			entry.endedAt = &ended
			entry.detail = formatExitDetail(waitErr, m.redactor)
			snap := entry.snapshotLocked(m.redactor)
			entry.mu.Unlock()
			m.storeEntry(key, entry)
			return snap, nil
		case <-initialTimer.C:
		}

		if probeLoopbackPort(port) {
			entry.mu.Lock()
			if entry.state == "starting" {
				entry.state = "running"
			}
			entry.mu.Unlock()
		}

		m.storeEntry(key, entry)
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			m.superviseEnvironment(entry, waitErrCh)
		}()

		entry.mu.Lock()
		snap := entry.snapshotLocked(m.redactor)
		entry.mu.Unlock()
		return snap, nil
	}
	if lastErr == nil {
		lastErr = errors.New("failed to start environment")
	}
	return protocol.IssueEnvironmentSnapshot{}, lastErr
}

func (m *EnvironmentManager) storeEntry(key envInstanceKey, entry *managedEnvironment) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries[key] = entry
}

func (m *EnvironmentManager) superviseEnvironment(entry *managedEnvironment, waitErrCh <-chan error) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case waitErr := <-waitErrCh:
			ended := time.Now().UTC()
			entry.mu.Lock()
			wasStopping := entry.stopping
			if wasStopping {
				entry.state = "stopped"
				entry.detail = ""
			} else {
				entry.state = "exited"
				entry.detail = formatExitDetail(waitErr, m.redactor)
			}
			if entry.endedAt == nil {
				entry.endedAt = &ended
			}
			rtID := entry.runtimeID
			gen := entry.generation
			snap := entry.snapshotLocked(m.redactor)
			entry.mu.Unlock()

			if !wasStopping {
				m.emitReport(rtID, gen, snap)
			}
			return

		case <-ticker.C:
			entry.mu.Lock()
			state := entry.state
			stopping := entry.stopping
			port := entry.port
			entry.mu.Unlock()
			if stopping || state != "starting" {
				continue
			}
			if probeLoopbackPort(port) {
				entry.mu.Lock()
				if entry.state == "starting" && !entry.stopping {
					entry.state = "running"
					rtID := entry.runtimeID
					gen := entry.generation
					snap := entry.snapshotLocked(m.redactor)
					entry.mu.Unlock()
					m.emitReport(rtID, gen, snap)
				} else {
					entry.mu.Unlock()
				}
			}
		}
	}
}

func (m *EnvironmentManager) emitReport(runtimeID uuid.UUID, generation int64, snap protocol.IssueEnvironmentSnapshot) {
	if m.report == nil || runtimeID == uuid.Nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m.report(ctx, runtimeID, generation, snap)
}

func (m *EnvironmentManager) Logs(req protocol.EnvironmentLogsRequest) (protocol.EnvironmentLogsResponse, error) {
	if req.IssueID == uuid.Nil || strings.TrimSpace(req.LocalKey) == "" {
		return protocol.EnvironmentLogsResponse{}, errors.New("issue_id and local_key are required")
	}
	key := envInstanceKey{issueID: req.IssueID, localKey: strings.TrimSpace(req.LocalKey)}
	m.mu.Lock()
	entry := m.entries[key]
	m.mu.Unlock()
	if entry == nil || entry.logs == nil {
		return protocol.EnvironmentLogsResponse{}, errEnvNotFound
	}
	logs, truncated := entry.logs.Snapshot(m.redactor)
	return protocol.EnvironmentLogsResponse{
		Logs:      logs,
		Truncated: truncated,
	}, nil
}

// ServesFrom reports whether any starting or running environment serves from dir
// (or a subdirectory/ancestor overlapping dir).
func (m *EnvironmentManager) ServesFrom(dir string) bool {
	if m == nil || strings.TrimSpace(dir) == "" {
		return false
	}
	cleanDir, err := canonicalPath(dir)
	if err != nil {
		cleanDir = filepath.Clean(dir)
	}
	m.mu.Lock()
	list := make([]*managedEnvironment, 0, len(m.entries))
	for _, e := range m.entries {
		list = append(list, e)
	}
	m.mu.Unlock()

	for _, e := range list {
		e.mu.Lock()
		active := (e.state == "starting" || e.state == "running") && !e.stopping
		rootDir := e.rootDir
		cwd := e.cwd
		e.mu.Unlock()
		if !active {
			continue
		}
		if pathsOverlap(cleanDir, rootDir) || pathsOverlap(cleanDir, cwd) {
			return true
		}
	}
	return false
}

func pathsOverlap(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if _, ok := within(a, b); ok {
		return true
	}
	if _, ok := within(b, a); ok {
		return true
	}
	return false
}

func (m *EnvironmentManager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		m.wg.Wait()
		return
	}
	m.closed = true
	entries := make([]*managedEnvironment, 0, len(m.entries))
	for _, e := range m.entries {
		entries = append(entries, e)
	}
	m.mu.Unlock()

	for _, e := range entries {
		e.mu.Lock()
		e.stopping = true
		proc := e.proc
		done := e.done
		e.mu.Unlock()
		if proc != nil && done != nil {
			terminateEnvProcessGroup(proc, 500*time.Millisecond, done)
		}
	}
	m.wg.Wait()
}

func allocateFreeLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("allocate free port: %w", err)
	}
	addr, ok := ln.Addr().(*net.TCPAddr)
	_ = ln.Close()
	if !ok || addr.Port <= 0 {
		return 0, errors.New("failed to determine allocated port")
	}
	return addr.Port, nil
}

func probeLoopbackPort(port int) bool {
	if port <= 0 {
		return false
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 150*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func formatEnvironmentURL(template string, port int) string {
	trimmed := strings.TrimSpace(template)
	portStr := strconv.Itoa(port)
	if trimmed != "" {
		out := strings.ReplaceAll(trimmed, "{port}", portStr)
		out = strings.ReplaceAll(out, "${PORT}", portStr)
		return out
	}
	if port > 0 {
		return "http://127.0.0.1:" + portStr
	}
	return ""
}

func buildSanitizedEnvironmentEnv(port int) []string {
	raw := os.Environ()
	out := make([]string, 0, len(raw)+2)
	for _, entry := range raw {
		k, _, _ := strings.Cut(entry, "=")
		upper := strings.ToUpper(k)
		if strings.HasPrefix(upper, "BATON_") || upper == "PORT" || upper == "HOST" {
			continue
		}
		out = append(out, entry)
	}
	out = append(out, "HOST=127.0.0.1")
	if port > 0 {
		out = append(out, "PORT="+strconv.Itoa(port))
	}
	return out
}

func formatExitDetail(err error, redactor *agent.Redactor) string {
	if err == nil {
		return "process exited with code 0"
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return fmt.Sprintf("process exited with code %d", exitErr.ExitCode())
	}
	msg := err.Error()
	if redactor != nil {
		msg = redactor.RedactString(msg)
	}
	return truncateUTF8(msg, 256)
}
