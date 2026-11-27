package pi

import "baton/server/pkg/protocol"

type piUsage struct {
	Input       int64 `json:"input"`
	Output      int64 `json:"output"`
	CacheRead   int64 `json:"cacheRead"`
	CacheWrite  int64 `json:"cacheWrite"`
	TotalTokens int64 `json:"totalTokens"`
	Cost        *struct {
		Total *float64 `json:"total"`
	} `json:"cost"`
}

type modelKey struct{ provider, model string }

type usageCounter struct {
	tokens [5]int64
	cost   float64
	known  bool
}

func (s *stream) observe(raw *piUsage, complete bool) {
	if raw == nil && !complete {
		return
	}
	if raw != nil {
		if s.usage == nil {
			s.usage = &usageCounter{}
		}
		for i, value := range [...]int64{raw.Input, raw.Output, raw.CacheRead, raw.CacheWrite, raw.TotalTokens} {
			s.usage.tokens[i] = max(s.usage.tokens[i], value)
		}
		if raw.Cost != nil && raw.Cost.Total != nil {
			s.usage.cost = max(s.usage.cost, *raw.Cost.Total)
			s.usage.known = true
		}
	}
	usage := s.usage
	if complete {
		s.usage = nil
	}
	if usage == nil || s.model.provider == "" || s.model.model == "" {
		return
	}

	total := s.totals[s.model]
	for i, value := range usage.tokens {
		total.tokens[i] += value
	}
	total.cost += usage.cost
	total.known = total.known || usage.known
	if complete {
		if s.totals == nil {
			s.totals = make(map[modelKey]usageCounter)
		}
		s.totals[s.model] = total
	}
	if raw == nil {
		return
	}
	snapshot := protocol.UsageSnapshot{
		Provider:         s.redactor.RedactString(s.model.provider),
		Model:            s.redactor.RedactString(s.model.model),
		InputTokens:      total.tokens[0],
		OutputTokens:     total.tokens[1],
		CacheReadTokens:  total.tokens[2],
		CacheWriteTokens: total.tokens[3],
		TotalTokens:      total.tokens[4],
		ObservationSeq:   s.seq + 1,
	}
	if total.known {
		snapshot.CostUSD = &total.cost
	}
	s.seq++
	send(s.ctx, s.session.usage, snapshot)
}
