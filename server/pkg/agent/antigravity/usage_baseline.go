package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

const (
	usageBaselinesFilename = ".agy-usage-baselines.json"
	maxUsageBaselines      = 256
	maxBaselineSessionLen  = 256
	redactedSessionMarker  = "[REDACTED]"
)

type usageTotals struct {
	InputTokens     int64 `json:"input_tokens"`
	OutputTokens    int64 `json:"output_tokens"`
	CacheReadTokens int64 `json:"cache_read_tokens"`
	TotalTokens     int64 `json:"total_tokens"`
	UpdatedAtUnix   int64 `json:"updated_at_unix"`
}

var usageBaselineMu sync.Mutex

// isValidBaselineSessionID matches daemon.validSessionID and additionally guards
// persisted map keys against whitespace and redacted placeholder tokens.
func isValidBaselineSessionID(id string) bool {
	if id == "" || len(id) > maxBaselineSessionLen || !utf8.ValidString(id) || strings.Contains(id, redactedSessionMarker) {
		return false
	}
	return !strings.ContainsFunc(id, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	})
}

func computeDeltaFromBaselines(baselines map[string]usageTotals, resumedSessionID, convID string, current usageTotals) usageTotals {
	delta := current
	if resumedSessionID != "" && resumedSessionID == convID {
		if prev, ok := baselines[convID]; ok &&
			current.InputTokens >= prev.InputTokens &&
			current.OutputTokens >= prev.OutputTokens &&
			current.CacheReadTokens >= prev.CacheReadTokens &&
			current.TotalTokens >= prev.TotalTokens {
			delta = usageTotals{
				InputTokens:     current.InputTokens - prev.InputTokens,
				OutputTokens:    current.OutputTokens - prev.OutputTokens,
				CacheReadTokens: current.CacheReadTokens - prev.CacheReadTokens,
				TotalTokens:     current.TotalTokens - prev.TotalTokens,
			}
			delta.TotalTokens = max(delta.TotalTokens, delta.InputTokens+delta.OutputTokens+delta.CacheReadTokens)
		}
	}
	return delta
}

// computeTurnUsageDelta translates agy's session-cumulative result.usage into a per-turn
// delta without mutating disk state; callers persist the watermark only once the attempt is
// accepted outward by cliproc.StartWithResumeFallback.
func computeTurnUsageDelta(sessionDir, resumedSessionID, convID string, current usageTotals) (usageTotals, bool, error) {
	sessionDir = strings.TrimSpace(sessionDir)
	resumedSessionID = strings.TrimSpace(resumedSessionID)
	convID = strings.TrimSpace(convID)
	if sessionDir == "" || !isValidBaselineSessionID(convID) {
		return current, false, nil
	}

	usageBaselineMu.Lock()
	defer usageBaselineMu.Unlock()

	path := filepath.Join(sessionDir, usageBaselinesFilename)
	baselines, err := loadUsageBaselines(path)
	if err != nil {
		return current, false, err
	}
	return computeDeltaFromBaselines(baselines, resumedSessionID, convID, current), true, nil
}

// commitUsageBaseline persists the updated cumulative watermark for convID in sessionDir.
// Unreadable or corrupt baseline files are preserved untouched instead of overwriting other sessions.
func commitUsageBaseline(sessionDir, convID string, current usageTotals) error {
	sessionDir = strings.TrimSpace(sessionDir)
	convID = strings.TrimSpace(convID)
	if sessionDir == "" || !isValidBaselineSessionID(convID) {
		return nil
	}

	usageBaselineMu.Lock()
	defer usageBaselineMu.Unlock()

	path := filepath.Join(sessionDir, usageBaselinesFilename)
	baselines, err := loadUsageBaselines(path)
	if err != nil {
		return err
	}
	current.UpdatedAtUnix = time.Now().Unix()
	baselines[convID] = current
	pruneUsageBaselines(baselines, maxUsageBaselines)
	if saveErr := saveUsageBaselines(path, baselines); saveErr != nil {
		return fmt.Errorf("save usage baselines: %w", saveErr)
	}
	return nil
}

// pendingUsageBaseline holds an in-flight attempt's computed watermark so it is
// written to disk only after StartWithResumeFallback accepts that attempt.
type pendingUsageBaseline struct {
	mu         sync.Mutex
	sessionDir string
	convID     string
	totals     usageTotals
	redactor   *agent.Redactor
	ready      bool
}

func (b *pendingUsageBaseline) record(sessionDir, convID string, totals usageTotals, redactor *agent.Redactor) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.sessionDir = sessionDir
	b.convID = convID
	b.totals = totals
	b.redactor = redactor
	b.ready = true
	b.mu.Unlock()
}

func (b *pendingUsageBaseline) commit() {
	if b == nil {
		return
	}
	b.mu.Lock()
	ready := b.ready
	sessionDir, convID, totals, redactor := b.sessionDir, b.convID, b.totals, b.redactor
	b.ready = false
	b.mu.Unlock()
	if !ready {
		return
	}
	if err := commitUsageBaseline(sessionDir, convID, totals); err != nil {
		msg := err.Error()
		if redactor != nil {
			msg = redactor.RedactString(msg)
		}
		slog.Warn("antigravity usage baseline persistence failed", "error", msg)
	}
}

type usageBaselineSession struct {
	inner      agent.Session
	usage      chan protocol.UsageSnapshot
	commitOnce sync.Once
	commitFn   func()
}

func wrapUsageBaselineSession(inner agent.Session, commitFn func()) agent.Session {
	wrapped := &usageBaselineSession{
		inner:    inner,
		usage:    make(chan protocol.UsageSnapshot, 4),
		commitFn: commitFn,
	}
	go func() {
		defer close(wrapped.usage)
		for u := range inner.Usage() {
			wrapped.usage <- u
		}
		// inner.Usage() closes only after StartWithResumeFallback has finalized the
		// winning attempt and forwarded all outward usage snapshots for it.
		wrapped.commit()
	}()
	if steerable, ok := inner.(agent.SteerableSession); ok {
		return &steerableUsageBaselineSession{
			usageBaselineSession: wrapped,
			steerable:            steerable,
		}
	}
	return wrapped
}

func (s *usageBaselineSession) commit() {
	s.commitOnce.Do(s.commitFn)
}

func (s *usageBaselineSession) Events() <-chan agent.Event           { return s.inner.Events() }
func (s *usageBaselineSession) Usage() <-chan protocol.UsageSnapshot { return s.usage }
func (s *usageBaselineSession) SessionID() <-chan string             { return s.inner.SessionID() }
func (s *usageBaselineSession) Cancel()                              { s.inner.Cancel() }

func (s *usageBaselineSession) Wait() (agent.Result, error) {
	res, err := s.inner.Wait()
	s.commit()
	return res, err
}

type steerableUsageBaselineSession struct {
	*usageBaselineSession
	steerable agent.SteerableSession
}

var (
	_ agent.SteerableSession = (*steerableUsageBaselineSession)(nil)
	_ agent.DeferredSteerAck = (*steerableUsageBaselineSession)(nil)
)

func (s *steerableUsageBaselineSession) Ready() <-chan struct{}   { return s.steerable.Ready() }
func (s *steerableUsageBaselineSession) Settled() <-chan struct{} { return s.steerable.Settled() }
func (s *steerableUsageBaselineSession) IsSteerable() bool        { return s.steerable.IsSteerable() }
func (s *steerableUsageBaselineSession) Steer(ctx context.Context, inputID, message string) (agent.SteerOutcome, error) {
	return s.steerable.Steer(ctx, inputID, message)
}
func (s *steerableUsageBaselineSession) AcksSteerOnTakeUp() bool {
	if ack, ok := s.steerable.(agent.DeferredSteerAck); ok {
		return ack.AcksSteerOnTakeUp()
	}
	return false
}

func loadUsageBaselines(path string) (map[string]usageTotals, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return make(map[string]usageTotals), nil
		}
		return nil, fmt.Errorf("read usage baselines: %w", err)
	}
	var out map[string]usageTotals
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("parse usage baselines: %w", err)
	}
	if out == nil {
		return nil, errors.New("parse usage baselines: null object")
	}
	return out, nil
}

func pruneUsageBaselines(baselines map[string]usageTotals, limit int) {
	if len(baselines) <= limit {
		return
	}
	type entry struct {
		id string
		ts int64
	}
	entries := make([]entry, 0, len(baselines))
	for id, totals := range baselines {
		entries = append(entries, entry{id: id, ts: totals.UpdatedAtUnix})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].ts != entries[j].ts {
			return entries[i].ts < entries[j].ts
		}
		return entries[i].id < entries[j].id
	})
	for _, evict := range entries[:len(entries)-limit] {
		delete(baselines, evict.id)
	}
}

func saveUsageBaselines(path string, baselines map[string]usageTotals) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(baselines)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".agy-usage-baselines-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
