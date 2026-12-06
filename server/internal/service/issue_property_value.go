package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
)

const (
	// MaxIssuePropertyValuesBytes caps the stored JSON of all property values of one issue.
	MaxIssuePropertyValuesBytes = 16 << 10
	maxIssuePropertyTextRunes   = 2000
	maxIssuePropertyURLBytes    = 2048
	maxIssuePropertyActors      = 20
)

// SetPropertyValue sets or, for a JSON null, clears one property value of an
// issue. Only that key changes, so concurrent writes to other properties of the
// same issue are kept. Members and runs that may edit the issue's text may write.
func (s *IssueService) SetPropertyValue(ctx context.Context, wsID uuid.UUID, ref string, propertyID uuid.UUID, raw json.RawMessage) (Issue, error) {
	if err := DenyChatRunPrincipal(ctx); err != nil {
		return Issue{}, err
	}
	actor, err := ActorFromContext(ctx)
	if err != nil {
		return Issue{}, err
	}
	principal, run := RunPrincipalFrom(ctx)
	if run {
		if principal.WorkspaceID != wsID {
			return Issue{}, runWorkspaceForbidden(principal.WorkspaceID)
		}
		if principal.IssueCreation {
			return Issue{}, RunForbidden("delegated issue-creation run token cannot set properties on existing issues")
		}
	}
	clearing := bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
	var issue Issue
	var changed bool
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		loaded, err := LoadIssue(ctx, q, workspace, ref)
		if err != nil {
			return err
		}
		if run && !principal.IsChiefOfStaff && (principal.Scope != "issue" || principal.IssueID != loaded.ID) {
			return runOtherIssueForbidden(ctx, q, workspace, principal, loaded, "set properties on")
		}
		property, err := q.LockIssuePropertyForShare(ctx, db.LockIssuePropertyForShareParams{WorkspaceID: wsID, ID: propertyID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrIssuePropertyNotFound
		}
		if err != nil {
			return fmt.Errorf("lock issue property: %w", err)
		}
		var value []byte
		var actors []Actor
		if !clearing {
			if property.ArchivedAt.Valid {
				return ErrValidation{Field: "value", Message: fmt.Sprintf("%q is archived; it only accepts null to clear its value", property.Name)}
			}
			if value, actors, err = normalizeIssuePropertyValue(property, raw); err != nil {
				return err
			}
		}
		row, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: loaded.ID})
		if err != nil {
			return issueLookupError("lock issue for property value", err)
		}
		if err := checkIssueVisible(ctx, q, wsID, row); err != nil {
			return err
		}
		if err := checkIssuePropertyActors(ctx, q, wsID, agentRequester(ctx, actor), property.Name, actors); err != nil {
			return err
		}
		if run {
			if err := fenceRunWrite(ctx, q, wsID, s.now); err != nil {
				return err
			}
		}
		key := property.ID.String()
		var current map[string]json.RawMessage
		if err := json.Unmarshal(row.PropertyValues, &current); err != nil {
			return fmt.Errorf("decode issue property values: %w", err)
		}
		existing, has := current[key]
		if clearing && !has || !clearing && has && sameJSON(existing, value) {
			issue, err = readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, row)
			return err
		}
		var updated db.Issue
		if clearing {
			updated, err = q.ClearIssuePropertyValue(ctx, db.ClearIssuePropertyValueParams{
				WorkspaceID: wsID, ID: row.ID, PropertyKey: key, UpdatedAt: s.now(),
			})
		} else {
			updated, err = q.SetIssuePropertyValue(ctx, db.SetIssuePropertyValueParams{
				WorkspaceID: wsID, ID: row.ID, PropertyKey: key, Value: value, UpdatedAt: s.now(), MaxBytes: MaxIssuePropertyValuesBytes,
			})
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrValidation{Field: "value", Message: fmt.Sprintf("an issue's property values must stay within %d bytes of JSON", MaxIssuePropertyValuesBytes)}
			}
		}
		if err != nil {
			return fmt.Errorf("write issue property value: %w", err)
		}
		changed = true
		issue, err = readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, updated)
		return err
	})
	if err != nil {
		return Issue{}, err
	}
	if changed {
		// Property edits refresh open clients only; outgoing webhooks would carry no detail of the change.
		s.publishNoWebhook(wsID, actor, EventIssueUpdated, issue)
	}
	return issue, nil
}

func sameJSON(a, b []byte) bool {
	var left, right any
	return json.Unmarshal(a, &left) == nil && json.Unmarshal(b, &right) == nil && reflect.DeepEqual(left, right)
}

// normalizeIssuePropertyValue checks raw against the definition and returns the
// JSON to store and the actors it names, which the caller checks after locking.
func normalizeIssuePropertyValue(property db.IssueProperty, raw json.RawMessage) ([]byte, []Actor, error) {
	invalid := func(format string, args ...any) error {
		return ErrValidation{Field: "value", Message: fmt.Sprintf("%q ", property.Name) + fmt.Sprintf(format, args...)}
	}
	var options []string
	if err := json.Unmarshal(property.Options, &options); err != nil {
		return nil, nil, fmt.Errorf("decode issue property options: %w", err)
	}
	var value any
	switch property.Kind {
	case IssuePropertyText:
		var text string
		if json.Unmarshal(raw, &text) != nil {
			return nil, nil, invalid("expects a JSON string")
		}
		switch {
		case strings.TrimSpace(text) == "":
			return nil, nil, invalid("expects text; send null to clear it")
		case strings.ContainsRune(text, 0):
			return nil, nil, invalid("text must not contain null characters")
		case utf8.RuneCountInString(text) > maxIssuePropertyTextRunes:
			return nil, nil, invalid("text must be at most %d characters", maxIssuePropertyTextRunes)
		}
		value = text
	case IssuePropertyNumber:
		var number float64
		if json.Unmarshal(raw, &number) != nil || math.IsInf(number, 0) || math.IsNaN(number) {
			return nil, nil, invalid("expects a finite JSON number")
		}
		value = number
	case IssuePropertyCheckbox:
		var checked bool
		if json.Unmarshal(raw, &checked) != nil {
			return nil, nil, invalid("expects true or false")
		}
		value = checked
	case IssuePropertyDate:
		var text string
		if json.Unmarshal(raw, &text) != nil || !validCalendarDate(text) {
			return nil, nil, invalid("expects a date as YYYY-MM-DD")
		}
		value = text
	case IssuePropertyURL:
		var text string
		if json.Unmarshal(raw, &text) != nil || !validPropertyURL(text) {
			return nil, nil, invalid("expects an http:// or https:// URL of at most %d characters", maxIssuePropertyURLBytes)
		}
		value = text
	case IssuePropertySelect:
		var choice string
		if json.Unmarshal(raw, &choice) != nil || !slices.Contains(options, choice) {
			return nil, nil, invalid("expects one of its options: %s", quotedOptions(options))
		}
		value = choice
	case IssuePropertyMultiSelect:
		var choices []string
		if json.Unmarshal(raw, &choices) != nil || len(choices) == 0 {
			return nil, nil, invalid("expects a non-empty array of distinct options from: %s; send null to clear it", quotedOptions(options))
		}
		for _, choice := range choices {
			if !slices.Contains(options, choice) || countOf(choices, choice) > 1 {
				return nil, nil, invalid("expects distinct options from: %s; got %q", quotedOptions(options), choice)
			}
		}
		// Store choices in the definition's option order so every client lists them alike.
		value = slices.DeleteFunc(slices.Clone(options), func(option string) bool { return !slices.Contains(choices, option) })
	case IssuePropertyActor:
		actor, err := decodePropertyActor(raw)
		if err != nil {
			return nil, nil, invalid(`expects {"type":"member"|"agent","id":"<uuid>"}`)
		}
		encoded, err := json.Marshal(actor)
		if err != nil {
			return nil, nil, fmt.Errorf("encode issue property actor: %w", err)
		}
		return encoded, []Actor{actor}, nil
	case IssuePropertyMultiActor:
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil || len(items) == 0 || len(items) > maxIssuePropertyActors {
			return nil, nil, invalid(`expects an array of 1 to %d distinct {"type":"member"|"agent","id":"<uuid>"} objects; send null to clear it`, maxIssuePropertyActors)
		}
		actors := make([]Actor, 0, len(items))
		for _, item := range items {
			actor, err := decodePropertyActor(item)
			if err != nil || slices.Contains(actors, actor) {
				return nil, nil, invalid(`expects an array of 1 to %d distinct {"type":"member"|"agent","id":"<uuid>"} objects`, maxIssuePropertyActors)
			}
			actors = append(actors, actor)
		}
		encoded, err := json.Marshal(actors)
		if err != nil {
			return nil, nil, fmt.Errorf("encode issue property actors: %w", err)
		}
		return encoded, actors, nil
	default:
		return nil, nil, fmt.Errorf("issue property %s has unknown kind %q", property.ID, property.Kind)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, nil, fmt.Errorf("encode issue property value: %w", err)
	}
	return encoded, nil, nil
}

func countOf(values []string, value string) int {
	n := 0
	for _, item := range values {
		if item == value {
			n++
		}
	}
	return n
}

func quotedOptions(options []string) string {
	quoted := make([]string, len(options))
	for i, option := range options {
		quoted[i] = fmt.Sprintf("%q", option)
	}
	return strings.Join(quoted, ", ")
}

func validCalendarDate(text string) bool {
	parsed, err := time.Parse(time.DateOnly, text)
	return err == nil && parsed.Format(time.DateOnly) == text
}

func validPropertyURL(text string) bool {
	if text == "" || len(text) > maxIssuePropertyURLBytes || strings.ContainsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return false
	}
	parsed, err := url.Parse(text)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != ""
}

func decodePropertyActor(raw json.RawMessage) (Actor, error) {
	var in struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil {
		return Actor{}, err
	}
	if decoder.Decode(new(json.RawMessage)) != io.EOF {
		return Actor{}, errors.New("trailing data after actor")
	}
	id, err := uuid.Parse(in.ID)
	if err != nil || id == uuid.Nil || (in.Type != ActorMember && in.Type != ActorAgent) {
		return Actor{}, errors.New("invalid actor")
	}
	return Actor{Type: in.Type, ID: id}, nil
}

// checkIssuePropertyActors confirms each actor belongs to the workspace and is
// visible to requester. Members are read without a lock because members may not
// be locked after a ranked table; agents are share-locked in ID order.
func checkIssuePropertyActors(ctx context.Context, q *db.Queries, wsID, requester uuid.UUID, name string, actors []Actor) error {
	var members, agents []uuid.UUID
	for _, actor := range actors {
		if actor.Type == ActorMember {
			members = append(members, actor.ID)
		} else {
			agents = append(agents, actor.ID)
		}
	}
	if len(members) > 0 {
		found, err := q.ListWorkspaceMemberUserIDs(ctx, db.ListWorkspaceMemberUserIDsParams{WorkspaceID: wsID, UserIds: members})
		if err != nil {
			return fmt.Errorf("check issue property members: %w", err)
		}
		for _, id := range members {
			if !slices.Contains(found, id) {
				return ErrValidation{Field: "value", Message: fmt.Sprintf("%q: member %s is not in this workspace", name, id)}
			}
		}
	}
	if len(agents) > 0 {
		slices.SortFunc(agents, compareUUID)
		rows, err := q.LockIssuePropertyAgents(ctx, db.LockIssuePropertyAgentsParams{WorkspaceID: wsID, Ids: agents})
		if err != nil {
			return fmt.Errorf("lock issue property agents: %w", err)
		}
		for _, id := range agents {
			i := slices.IndexFunc(rows, func(row db.LockIssuePropertyAgentsRow) bool { return row.ID == id })
			denied := ErrValidation{Field: "value", Message: fmt.Sprintf("%q: agent %s is not an active agent you can see in this workspace", name, id)}
			if i < 0 {
				return denied
			}
			agent := db.Agent{WorkspaceID: wsID, ID: id, Visibility: rows[i].Visibility, CreatedBy: rows[i].CreatedBy}
			if err := requireAgentAccess(ctx, q, agent, requester, denied); err != nil {
				return err
			}
		}
	}
	return nil
}
