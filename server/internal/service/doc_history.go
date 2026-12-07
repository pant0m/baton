package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"baton/server/internal/docmerge"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type BlockAuthor struct {
	Actor
	Start     int       `json:"start"`
	End       int       `json:"end"`
	UpdatedAt time.Time `json:"updated_at"`
}
type DocSource struct {
	DocID    *uuid.UUID `json:"doc_id,omitempty"`
	ThreadID *uuid.UUID `json:"thread_id,omitempty"`
	Kind     string     `json:"kind"`
	ID       uuid.UUID  `json:"id"`
	Label    string     `json:"label,omitempty"`
}
type EditDocInput struct {
	Old        string  `json:"old"`
	New        string  `json:"new"`
	ReplaceAll bool    `json:"replace_all"`
	Summary    *string `json:"summary"`
}

func (s *DocService) Edit(ctx context.Context, ws, id uuid.UUID, actor Actor, in EditDocInput) (DocDetail, error) {
	if in.Old == "" {
		return DocDetail{}, ErrValidation{Field: "old", Message: "old text must not be empty"}
	}
	return s.Update(ctx, ws, id, actor, UpdateDocInput{edit: &in, Summary: in.Summary})
}
func applyDocEdit(content string, in EditDocInput) (string, string) {
	first := strings.Index(content, in.Old)
	if first < 0 {
		return "", "not_found"
	}
	if !in.ReplaceAll && strings.Contains(content[first+1:], in.Old) {
		return "", "ambiguous"
	}
	if growth := len(in.New) - len(in.Old); growth > 0 && strings.Count(content, in.Old) > (maxDocContentSize-len(content))/growth {
		return "", "too_large"
	}
	return strings.ReplaceAll(content, in.Old, in.New), ""
}

func validRange(content string, start, end, previous int) bool {
	return start >= previous && start < end && end <= len(content) && utf8.RuneStart(content[start]) && (end == len(content) || utf8.RuneStart(content[end]))
}

func revisionAuthors(r db.DocRevision) ([]BlockAuthor, error) {
	var entries []struct {
		BlockAuthor
		LegacyEnd int `json:"source_end"`
	}
	if r.BlockAuthors == nil || NeutralDocMentions(r.Content) != r.Content {
		return []BlockAuthor{}, nil
	}
	if err := json.Unmarshal(r.BlockAuthors, &entries); err != nil {
		return nil, err
	}
	out := make([]BlockAuthor, 0, len(entries))
	end := 0
	for _, e := range entries {
		a := e.BlockAuthor
		if e.LegacyEnd != 0 {
			a.Start, a.End = end, e.LegacyEnd
		}
		if !validRange(r.Content, a.Start, a.End, end) {
			return []BlockAuthor{}, nil
		}
		if a.ID != uuid.Nil {
			out = append(out, a)
		}
		end = a.End
	}
	return out, nil
}

func blockAuthors(previous db.DocRevision, content string, writer BlockAuthor, writers []WriterRange) ([]BlockAuthor, error) {
	prior, err := revisionAuthors(previous)
	if err != nil {
		return nil, err
	}
	old, fresh := docmerge.Blocks(previous.Content), docmerge.Blocks(content)
	offsets := func(chunks []string) []int {
		ends := make([]int, len(chunks)+1)
		for i, text := range chunks {
			ends[i+1] = ends[i] + len(text)
		}
		return ends
	}
	o, n := offsets(old), offsets(fresh)
	var ranges []BlockAuthor
	cursor := 0
	keep := func(start, end, delta int) {
		for cursor < len(prior) && prior[cursor].End <= start {
			cursor++
		}
		for j := cursor; j < len(prior) && prior[j].Start < end; j++ {
			a := prior[j]
			a.Start = max(start, a.Start) + delta
			a.End = min(end, a.End) + delta
			if a.Start < a.End {
				ranges = append(ranges, a)
			}
		}
	}
	// A block is compared by its text alone. The blank lines after it only separate it from the next
	// block, so appending or removing a neighbour leaves its author as it was.
	text := func(chunks []string) []string {
		out := make([]string, len(chunks))
		for i, chunk := range chunks {
			out[i] = strings.TrimRight(chunk, " \t\r\n")
		}
		return out
	}
	oldText, freshText := text(old), text(fresh)
	same := func(i, j int) { keep(o[i], o[i]+min(len(old[i]), len(fresh[j])), n[j]-o[i]) }
	i, j := 0, 0
	for _, anchor := range append(docmerge.Anchors(oldText, freshText, freshText), docmerge.Anchor{Base: len(old), Current: len(fresh)}) {
		// Between unique anchors, equally sized gaps still identify unchanged
		// blocks by position even if their text occurs more than once.
		aligned := anchor.Base-i == anchor.Current-j
		for k := j; k < anchor.Current; k++ {
			oldIndex := i + k - j
			if aligned && oldText[oldIndex] == freshText[k] {
				same(oldIndex, k)
			} else {
				a := writer
				a.Start, a.End = n[k], n[k+1]
				ranges = append(ranges, a)
			}
		}
		i, j = anchor.Base, anchor.Current
		if i < len(old) {
			same(i, j)
			i++
			j++
		}
	}
	// Explicit serializer spans supersede inferred ownership, including in
	// previously unattributed gaps. Both streams are sorted and disjoint.
	out := make([]BlockAuthor, 0, len(ranges)+len(writers))
	for _, w := range writers {
		for len(ranges) > 0 && ranges[0].Start < w.End {
			a := ranges[0]
			if a.Start < w.Start {
				prefix := a
				prefix.End = min(a.End, w.Start)
				out = append(out, prefix)
			}
			if a.End > w.End {
				ranges[0].Start = w.End
				break
			}
			ranges = ranges[1:]
		}
		out = append(out, BlockAuthor{Actor: w.Actor, UpdatedAt: writer.UpdatedAt, Start: w.Start, End: w.End})
	}
	return append(out, ranges...), nil
}
func setRevisionMetadata(ctx context.Context, q *db.Queries, r *db.DocRevision, previous *db.DocRevision, authors []BlockAuthor) error {
	var err error
	r.BlockAuthors, err = json.Marshal(authors)
	if err != nil {
		return err
	}
	r.GroupRevision = r.Revision
	// A null start keeps pre-upgrade revisions out of subsequent save groups.
	if previous != nil {
		prev := *previous
		r.GroupStartedAt = pgconv.Timestamptz(r.CreatedAt)
		var prior, current []Actor
		if prev.Contributors != nil {
			if err := json.Unmarshal(prev.Contributors, &prior); err != nil {
				return err
			}
		}
		if r.Contributors != nil {
			if err := json.Unmarshal(r.Contributors, &current); err != nil {
				return err
			}
		}
		writer := Actor{Type: r.AuthorType, ID: r.AuthorID}
		sameWriter := r.AuthorType == ActorMember && r.AuthorType == prev.AuthorType && r.AuthorID == prev.AuthorID &&
			(len(prior) == 0 || len(prior) == 1 && prior[0] == writer) &&
			(len(current) == 0 || len(current) == 1 && current[0] == writer)
		standalone := r.Summary != "" || prev.Summary != "" || r.RunID.Valid || prev.RunID.Valid || r.Source != nil || prev.Source != nil
		if sameWriter && !standalone && prev.GroupStartedAt.Valid && !r.CreatedAt.After(prev.GroupStartedAt.Time.Add(30*time.Minute)) {
			r.GroupRevision = prev.GroupRevision
			r.GroupStartedAt = prev.GroupStartedAt
		}
	}
	return q.SetDocRevisionMetadata(ctx, db.SetDocRevisionMetadataParams{WorkspaceID: r.WorkspaceID, DocID: r.DocID, Revision: r.Revision, Contributors: r.Contributors, BlockAuthors: r.BlockAuthors, GroupRevision: r.GroupRevision, GroupStartedAt: r.GroupStartedAt, Source: r.Source, RunID: r.RunID})
}

func finishDocRevision(ctx context.Context, q *db.Queries, d db.Doc, r db.DocRevision, restore *db.DocRevision, live *LiveSave) (DocDetail, error) {
	var prev db.DocRevision
	var err error
	if r.Revision > 1 {
		prev, err = q.GetDocRevision(ctx, db.GetDocRevisionParams{WorkspaceID: d.WorkspaceID, DocID: d.ID, Revision: r.Revision - 1})
		if err != nil {
			return DocDetail{}, err
		}
	}
	writer := BlockAuthor{Actor: Actor{Type: r.AuthorType, ID: r.AuthorID}, UpdatedAt: r.CreatedAt}
	var authors []BlockAuthor
	if restore != nil {
		authors, err = revisionAuthors(*restore)
	} else {
		var writers []WriterRange
		if live != nil {
			if len(live.Contributors) == 0 {
				return DocDetail{}, ErrValidation{Field: "contributors", Message: "missing writers"}
			}
			r.Contributors, err = json.Marshal(live.Contributors)
			if err != nil {
				return DocDetail{}, err
			}
			writers = live.Writers
		}
		authors, err = blockAuthors(prev, r.Content, writer, writers)

	}
	if err != nil {
		return DocDetail{}, err
	}
	if run, ok := RunPrincipalFrom(ctx); ok && run.RunID != uuid.Nil {
		r.RunID = pgconv.UUID(run.RunID)
		var source DocSource
		if run.ChatID != uuid.Nil {
			source = DocSource{Kind: "chat", ID: run.ChatID}
			chat, e := q.GetChatInternal(ctx, db.GetChatInternalParams{WorkspaceID: d.WorkspaceID, ID: run.ChatID})
			if e != nil {
				return DocDetail{}, e
			}
			if chat.DocThreadID.Valid {
				source.Kind = "discussion"
				source.DocID = pgconv.PtrUUID(chat.DocID)
				source.ThreadID = pgconv.PtrUUID(chat.DocThreadID)
				root, e := q.GetDocComment(ctx, db.GetDocCommentParams{WorkspaceID: d.WorkspaceID, DocID: chat.DocID.Bytes, ID: chat.DocThreadID.Bytes})
				if e != nil {
					return DocDetail{}, e
				}
				source.Label = summarizeContextText(root.AnchorQuote, 80)
			}
		} else if run.IssueID != uuid.Nil {
			issue, e := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: d.WorkspaceID, ID: run.IssueID})
			if e != nil {
				return DocDetail{}, e
			}
			ws, e := issueWorkspace(ctx, q, d.WorkspaceID)
			if e != nil {
				return DocDetail{}, e
			}
			source = DocSource{Kind: "issue", ID: run.IssueID, Label: FormatIssueIdentifier(ws.IssuePrefix, issue.Number)}
		}
		if source.Kind != "" {
			r.Source, err = json.Marshal(source)
			if err != nil {
				return DocDetail{}, err
			}
		}
	}
	if err = setRevisionMetadata(ctx, q, &r, &prev, authors); err != nil {
		return DocDetail{}, err
	}
	if err = q.PruneDocIntermediateRevisions(ctx, db.PruneDocIntermediateRevisionsParams{WorkspaceID: d.WorkspaceID, DocID: pgconv.UUID(d.ID), Cutoff: r.CreatedAt.Add(-24 * time.Hour)}); err != nil {
		return DocDetail{}, err
	}
	out := toDocDetail(d)
	out.BlockAuthors = authors
	return out, nil
}

// A revision can refer to a task or discussion with a narrower audience.
type revisionSourceKey struct {
	kind string
	id   uuid.UUID
}

func visibleRevision(ctx context.Context, q *db.Queries, r db.DocRevision, readable map[revisionSourceKey]bool) (DocRevision, error) {
	out := toDocRevision(r)
	if r.BlockAuthors != nil {
		authors, err := revisionAuthors(r)
		if err != nil {
			return DocRevision{}, err
		}
		out.BlockAuthors, err = json.Marshal(authors)
		if err != nil {
			return DocRevision{}, err
		}
	}
	filter, user := docViewer(ctx)
	if !filter || r.Source == nil {
		return out, nil
	}
	var source DocSource
	if err := json.Unmarshal(r.Source, &source); err != nil {
		return DocRevision{}, err
	}
	if source.Kind != "discussion" && source.Kind != "issue" && source.Kind != "chat" {
		return out, nil
	}
	key := revisionSourceKey{source.Kind, source.ID}
	allowed, known := readable[key]
	if !known && user != uuid.Nil {
		var err error
		switch source.Kind {
		case "issue":
			if _, ok := ViewerFromContext(ctx); !ok {
				role := RoleMember
				if run, ok := RunPrincipalFrom(ctx); ok {
					role = run.ActiveOriginUserRole()
				}
				ctx = WithViewer(ctx, user, role)
			}
			_, err = LoadIssue(ctx, q, db.Workspace{ID: r.WorkspaceID}, source.ID.String())
		case "discussion", "chat":
			_, err = q.GetChat(ctx, db.GetChatParams{WorkspaceID: r.WorkspaceID, ID: source.ID, OwnerUserID: user})
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) && !errors.Is(err, ErrIssueNotFound) {
			return DocRevision{}, err
		}
		allowed = err == nil
		readable[key] = allowed
	}
	if !allowed {
		var err error
		out.Source, err = json.Marshal(struct {
			Kind string `json:"kind"`
		}{source.Kind})
		if err != nil {
			return DocRevision{}, err
		}
		out.RunID = nil
	}
	return out, nil
}

func (s *DocService) Revision(ctx context.Context, ws, id uuid.UUID, revision int32) (DocRevision, error) {
	return readDocSnapshot(ctx, s, ws, id, func(q *db.Queries, _ db.Doc) (DocRevision, error) {
		r, err := q.GetDocRevision(ctx, db.GetDocRevisionParams{WorkspaceID: ws, DocID: id, Revision: revision})
		if errors.Is(err, pgx.ErrNoRows) {
			return DocRevision{}, ErrDocNotFound
		}
		if err != nil {
			return DocRevision{}, err
		}
		return visibleRevision(ctx, q, r, make(map[revisionSourceKey]bool))
	})
}
