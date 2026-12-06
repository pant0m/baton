package service

import (
	"context"
	"encoding/json"
	"fmt"

	"baton/server/pkg/db/pgconv"
	"github.com/google/uuid"
)

type IssueGroupCount struct {
	Key   string `json:"key"`
	Count int64  `json:"count"`
}
type IssueAggregate struct {
	Total  int64             `json:"total"`
	Groups []IssueGroupCount `json:"groups"`
}

func normalizePropertyFilter(raw json.RawMessage) (json.RawMessage, error) {
	if raw == nil {
		return json.RawMessage("{}"), nil
	}
	var values map[string]json.RawMessage
	if len(raw) > 8192 || json.Unmarshal(raw, &values) != nil || values == nil || len(values) > 20 {
		return nil, ErrValidation{Field: "property_values", Message: "expected an object with up to 20 property UUIDs and at most 8 KiB"}
	}
	canonical := make(map[string]json.RawMessage, len(values))
	for key, value := range values {
		id, ok := parseIssueViewID(key)
		if !ok || string(value) == "null" {
			return nil, ErrValidation{Field: "property_values", Message: "expected property UUIDs mapped to non-null values"}
		}
		if _, exists := canonical[id.String()]; exists {
			return nil, ErrValidation{Field: "property_values", Message: "duplicate property UUID"}
		}
		canonical[id.String()] = value
	}
	return json.Marshal(canonical)
}

func (s *IssueService) Aggregate(ctx context.Context, ws uuid.UUID, raw json.RawMessage, project *uuid.UUID, group string) (IssueAggregate, error) {
	if !validIssueGroup(group) {
		return IssueAggregate{}, ErrValidation{Field: "group_by", Message: "expected status, type, label, assignee or property:<uuid>"}
	}
	if len(raw) == 0 {
		raw = json.RawMessage("{}")
	}
	filters, err := ParseIssueViewFilters(raw, project != nil)
	if err != nil {
		return IssueAggregate{}, err
	}
	wsRow, err := issueWorkspace(ctx, s.queries, ws)
	if err != nil {
		return IssueAggregate{}, fmt.Errorf("load issue prefix: %w", err)
	}
	in := issueListInputFromView(IssueView{Filters: filters, ProjectID: pgconv.UUIDPtr(project)})
	return aggregateIssuesWithTx(ctx, s.queries, ws, wsRow.IssuePrefix, s.now(), in, group)
}
