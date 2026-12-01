package acp

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"baton/server/pkg/protocol"
)

const costUSDTicksPerUSD = 10_000_000_000.0

type usageFields uint8

const (
	usageInput usageFields = 1 << iota
	usageOutput
	usageCacheRead
	usageCacheWrite
	usageCost
)

type usageSnapshot struct {
	inputTokens      int64
	rawInputTokens   int64
	outputTokens     int64
	cacheReadTokens  int64
	cacheWriteTokens int64
	costUSDTicks     int64
	fields           usageFields
	totalTokens      int64
	hasTotalTokens   bool
	inputNormalized  bool
}

func (s usageSnapshot) has(field usageFields) bool {
	return s.fields&field != 0
}

func (s *usageSnapshot) normalizeInput() {
	s.inputTokens = s.rawInputTokens
	s.inputNormalized = false
	if !s.has(usageInput) || !s.has(usageOutput) || !s.has(usageCacheRead) {
		return
	}
	if s.totalTokens <= 0 || s.cacheReadTokens <= 0 || s.cacheReadTokens > s.inputTokens {
		return
	}
	if s.totalTokens != s.inputTokens+s.outputTokens {
		return
	}
	s.inputTokens -= s.cacheReadTokens
	s.inputNormalized = true
}

func (s usageSnapshot) withFallback(fallback usageSnapshot) usageSnapshot {
	result := s
	inputFromFallback := false
	if fallback.has(usageInput) && (!result.has(usageInput) || result.rawInputTokens == 0) {
		result.inputTokens = fallback.inputTokens
		result.rawInputTokens = fallback.rawInputTokens
		result.inputNormalized = fallback.inputNormalized
		inputFromFallback = true
	}
	if fallback.has(usageOutput) && (!result.has(usageOutput) || result.outputTokens == 0) {
		result.outputTokens = fallback.outputTokens
	}
	if fallback.has(usageCacheRead) && (!result.has(usageCacheRead) || result.cacheReadTokens == 0) {
		result.cacheReadTokens = fallback.cacheReadTokens
	}
	if fallback.has(usageCacheWrite) && (!result.has(usageCacheWrite) || result.cacheWriteTokens == 0) {
		result.cacheWriteTokens = fallback.cacheWriteTokens
	}
	if fallback.has(usageCost) && (!result.has(usageCost) || fallback.costUSDTicks > result.costUSDTicks) {
		result.costUSDTicks = fallback.costUSDTicks
	}
	result.fields |= fallback.fields
	if inputFromFallback && fallback.inputNormalized {
		result.totalTokens = fallback.totalTokens
		result.hasTotalTokens = fallback.hasTotalTokens
	} else if !result.hasTotalTokens && fallback.hasTotalTokens {
		result.totalTokens = fallback.totalTokens
		result.hasTotalTokens = true
	}
	result.normalizeInput()
	return result
}

type usageAccumulator struct {
	inputTokens      int64
	outputTokens     int64
	cacheReadTokens  int64
	cacheWriteTokens int64
	costUSDTicks     int64
	fields           usageFields

	ambiguousInput    int64
	hasAmbiguousInput bool
	normalizedInput   int64
	normalizedTotal   int64
	hasNormalized     bool
}

func (a *usageAccumulator) has(field usageFields) bool {
	return a.fields&field != 0
}

func (a *usageAccumulator) merge(next usageSnapshot) {
	if next.has(usageInput) {
		if next.inputNormalized {
			if !a.hasNormalized ||
				next.totalTokens > a.normalizedTotal ||
				(next.totalTokens == a.normalizedTotal && next.inputTokens > a.normalizedInput) {
				a.normalizedInput = next.inputTokens
				a.normalizedTotal = next.totalTokens
				a.hasNormalized = true
			}
		} else if !a.hasAmbiguousInput || next.inputTokens > a.ambiguousInput {
			a.ambiguousInput = next.inputTokens
			a.hasAmbiguousInput = true
		}
	}
	if next.has(usageOutput) && (!a.has(usageOutput) || next.outputTokens > a.outputTokens) {
		a.outputTokens = next.outputTokens
	}
	if next.has(usageCacheRead) && (!a.has(usageCacheRead) || next.cacheReadTokens > a.cacheReadTokens) {
		a.cacheReadTokens = next.cacheReadTokens
	}
	if next.has(usageCacheWrite) && (!a.has(usageCacheWrite) || next.cacheWriteTokens > a.cacheWriteTokens) {
		a.cacheWriteTokens = next.cacheWriteTokens
	}
	if next.has(usageCost) && (!a.has(usageCost) || next.costUSDTicks > a.costUSDTicks) {
		a.costUSDTicks = next.costUSDTicks
	}
	a.fields |= next.fields

	switch {
	case !a.hasAmbiguousInput && a.hasNormalized:
		a.inputTokens = a.normalizedInput
	case a.hasAmbiguousInput && !a.hasNormalized:
		a.inputTokens = a.ambiguousInput
	case a.hasAmbiguousInput && a.hasNormalized:
		if a.normalizedTotal >= a.ambiguousInput+a.outputTokens {
			a.inputTokens = a.normalizedInput
		} else {
			a.inputTokens = a.ambiguousInput
		}
	}
}

func (a *usageAccumulator) present() bool {
	return a.inputTokens > 0 || a.outputTokens > 0 || a.cacheReadTokens > 0 || a.cacheWriteTokens > 0 || a.costUSDTicks > 0
}

func (a *usageAccumulator) snapshot(provider, model string) protocol.UsageSnapshot {
	if strings.TrimSpace(model) == "" {
		model = "default"
	}
	total := a.inputTokens + a.outputTokens + a.cacheReadTokens + a.cacheWriteTokens
	snap := protocol.UsageSnapshot{
		Provider:         provider,
		Model:            model,
		InputTokens:      a.inputTokens,
		OutputTokens:     a.outputTokens,
		CacheReadTokens:  a.cacheReadTokens,
		CacheWriteTokens: a.cacheWriteTokens,
		TotalTokens:      total,
	}
	if a.costUSDTicks > 0 {
		cost := float64(a.costUSDTicks) / costUSDTicksPerUSD
		snap.CostUSD = &cost
	}
	return snap
}

func parseUsageSnapshot(data json.RawMessage) usageSnapshot {
	if len(data) == 0 || string(data) == "null" {
		return usageSnapshot{}
	}
	var rawFields map[string]json.RawMessage
	if err := json.Unmarshal(data, &rawFields); err != nil {
		return usageSnapshot{}
	}

	var s usageSnapshot
	if v, ok := usageInt64(rawFields, "inputTokens", "input_tokens"); ok {
		s.inputTokens = v
		s.rawInputTokens = v
		s.fields |= usageInput
	}
	if v, ok := usageInt64(rawFields, "outputTokens", "output_tokens"); ok {
		s.outputTokens = v
		s.fields |= usageOutput
	}
	if v, ok := usageInt64(rawFields,
		"cachedReadTokens", "cacheReadTokens", "cached_input_tokens",
		"cache_read_tokens", "cache_read_input_tokens",
	); ok {
		s.cacheReadTokens = v
		s.fields |= usageCacheRead
	}
	if v, ok := usageInt64(rawFields,
		"cachedWriteTokens", "cacheWriteTokens", "cache_write_tokens",
		"cache_creation_input_tokens",
	); ok {
		s.cacheWriteTokens = v
		s.fields |= usageCacheWrite
	}
	if v, ok := usageInt64(rawFields, "costUsdTicks", "cost_usd_ticks"); ok {
		s.costUSDTicks = v
		s.fields |= usageCost
	}
	if v, ok := usageInt64(rawFields, "totalTokens", "total_tokens"); ok {
		s.totalTokens = v
		s.hasTotalTokens = true
	}
	s.normalizeInput()
	return s
}

func parseUsageSnapshotFromMeta(meta json.RawMessage) usageSnapshot {
	if len(meta) == 0 || string(meta) == "null" {
		return usageSnapshot{}
	}
	var envelope struct {
		Usage json.RawMessage `json:"usage"`
	}
	var preferred usageSnapshot
	if err := json.Unmarshal(meta, &envelope); err == nil && len(envelope.Usage) > 0 && string(envelope.Usage) != "null" {
		preferred = parseUsageSnapshot(envelope.Usage)
	}
	return preferred.withFallback(parseUsageSnapshot(meta))
}

func usageInt64(fields map[string]json.RawMessage, names ...string) (int64, bool) {
	for _, name := range names {
		raw, ok := fields[name]
		if !ok {
			continue
		}
		var n json.Number
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&n); err == nil {
			if v, err := n.Int64(); err == nil && v >= 0 {
				return v, true
			}
			if v, err := n.Float64(); err == nil && v >= 0 {
				return int64(v), true
			}
		}
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			if v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil && v >= 0 {
				return v, true
			}
		}
	}
	return 0, false
}
