package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"

	db "baton/server/pkg/db/generated"
)

type Mention struct {
	Type string    `json:"type"`
	ID   uuid.UUID `json:"id"`
}

var mentionParser = goldmark.DefaultParser()

func ParseMentions(body string) []Mention {
	mentions := make([]Mention, 0)
	if !strings.Contains(body, "mention://") {
		return mentions
	}
	seen := make(map[Mention]struct{})
	doc := mentionParser.Parse(text.NewReader([]byte(body)))
	// The walker never returns an error from this visitor.
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		link, ok := node.(*ast.Link)
		if !entering || !ok {
			return ast.WalkContinue, nil
		}
		target, ok := strings.CutPrefix(string(link.Destination), "mention://")
		if !ok {
			return ast.WalkContinue, nil
		}
		kind, idText, _ := strings.Cut(target, "/")
		switch kind {
		case "member", "agent", "squad", "issue":
		default:
			return ast.WalkContinue, nil
		}
		if len(idText) != 36 {
			return ast.WalkContinue, nil
		}
		id, err := uuid.Parse(idText)
		if err == nil {
			mention := Mention{Type: kind, ID: id}
			if _, found := seen[mention]; !found {
				seen[mention] = struct{}{}
				mentions = append(mentions, mention)
			}
		}
		return ast.WalkContinue, nil
	})
	return mentions
}

func IsNote(body string) bool {
	token := strings.TrimLeftFunc(body, unicode.IsSpace)
	if end := strings.IndexFunc(token, unicode.IsSpace); end >= 0 {
		token = token[:end]
	}
	return strings.EqualFold(token, "/note")
}

func commentMentions(ctx context.Context, q *db.Queries, wsID uuid.UUID, body string) ([]byte, error) {
	mentions := ParseMentions(body)
	var members, issues []uuid.UUID
	for _, mention := range mentions {
		switch mention.Type {
		case "member":
			members = append(members, mention.ID)
		case "issue":
			issues = append(issues, mention.ID)
		case "agent", "squad":
			return nil, ErrNotSupportedYet
		}
	}
	invalid := ErrValidation{Field: "body", Message: "mentions must refer to members or issues of this workspace"}
	if len(members) > 0 {
		exists, err := q.AllCommentMentionMembersExist(ctx, db.AllCommentMentionMembersExistParams{WorkspaceID: wsID, Ids: members})
		if err != nil {
			return nil, fmt.Errorf("validate comment member mentions: %w", err)
		}
		if !exists {
			return nil, invalid
		}
	}
	if len(issues) > 0 {
		exists, err := q.AllCommentMentionIssuesExist(ctx, db.AllCommentMentionIssuesExistParams{WorkspaceID: wsID, Ids: issues})
		if err != nil {
			return nil, fmt.Errorf("validate comment issue mentions: %w", err)
		}
		if !exists {
			return nil, invalid
		}
	}
	payload, err := json.Marshal(mentions)
	if err != nil {
		return nil, fmt.Errorf("encode comment mentions: %w", err)
	}
	return payload, nil
}
