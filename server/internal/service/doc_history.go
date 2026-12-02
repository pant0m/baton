package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"baton/server/internal/docmerge"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type BlockAuthor struct {
	Actor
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

type storedAuthor struct {
	BlockAuthor
	// The byte end binds an author to a source range across splitter upgrades.
	End int `json:"source_end,omitempty"`
}

func storedAuthors(r db.DocRevision) ([]BlockAuthor, error) {
	if r.BlockAuthors == nil {
		return nil, nil
	}
	var stored []storedAuthor
	if err := json.Unmarshal(r.BlockAuthors, &stored); err != nil {
		return nil, err
	}
	authors := make([]BlockAuthor, len(stored))
	for i, entry := range stored {
		authors[i] = entry.BlockAuthor
	}
	if len(stored) == 0 || stored[0].End != 0 || (!strings.HasPrefix(r.Content, "\uFEFF") && !strings.ContainsAny(r.Content, "|:")) {
		return authors, nil
	}
	legacy := docmerge.LegacyBlocks(r.Content)
	if len(legacy) != len(authors) {
		return nil, fmt.Errorf("invalid authors on revision %d", r.Revision)
	}
	blocks := docmerge.Blocks(r.Content)
	if slices.Equal(legacy, blocks) {
		return authors, nil
	}
	// Match byte ranges, not text or indices: identical paragraphs can have
	// different authors. Keep changed ranges unknown until somebody edits them.
	byRange := make(map[[2]int]BlockAuthor, len(legacy))
	start := 0
	for i, block := range legacy {
		end := start + len(block)
		byRange[[2]int{start, end}] = authors[i]
		start = end
	}
	authors = make([]BlockAuthor, len(blocks))
	start = 0
	for i, block := range blocks {
		end := start + len(block)
		authors[i] = byRange[[2]int{start, end}]
		start = end
	}
	return authors, nil
}

func displayAuthors(authors []BlockAuthor) []BlockAuthor {
	for _, author := range authors {
		if author.ID == uuid.Nil {
			return []BlockAuthor{}
		}
	}
	return authors
}
func revisionAuthors(r db.DocRevision) ([]BlockAuthor, error) {
	authors, err := storedAuthors(r)
	return displayAuthors(authors), err
}
func blockAuthors(previous db.DocRevision, content string, writer BlockAuthor, writers map[int]Actor) ([]BlockAuthor, error) {
	prior, err := storedAuthors(previous)
	if err != nil {
		return nil, err
	}
	old := docmerge.Blocks(previous.Content)
	if len(old) != len(prior) {
		return nil, fmt.Errorf("invalid authors on revision %d", previous.Revision)
	}
	byText := make(map[string][]BlockAuthor, len(old))
	for i, b := range old {
		key := strings.TrimRight(b, "\r\n")
		byText[key] = append(byText[key], prior[i])
	}
	blocks := docmerge.Blocks(content)
	authors := make([]BlockAuthor, len(blocks))
	for i, b := range blocks {
		key := strings.TrimRight(b, "\r\n")
		authors[i] = writer
		if actor, ok := writers[i]; ok {
			authors[i].Actor = actor
		}
		if candidates := byText[key]; len(candidates) > 0 {
			authors[i] = candidates[0]
			byText[key] = candidates[1:]
		}
	}
	return authors, nil
}

func setRevisionMetadata(ctx context.Context, q *db.Queries, r *db.DocRevision, previous *db.DocRevision, authors []BlockAuthor) error {
	var err error
	blocks := docmerge.Blocks(r.Content)
	if len(blocks) != len(authors) {
		return fmt.Errorf("invalid authors on revision %d", r.Revision)
	}
	stored := make([]storedAuthor, len(authors))
	end := 0
	for i, author := range authors {
		end += len(blocks[i])
		stored[i] = storedAuthor{author, end}
	}
	r.BlockAuthors, err = json.Marshal(stored)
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

func (live *LiveSave) blockWriters(content string) map[int]Actor {
	blocks := docmerge.Blocks(content)
	ends := make([]int, len(blocks))
	offset := 0
	for i, block := range blocks {
		offset += len(block)
		ends[i] = offset
	}
	writers := make(map[int]Actor)
	orders := make(map[int]int)
	for _, span := range live.Writers {
		if span.Start < 0 || span.Start >= span.End || span.End > len(content) || !slices.Contains(live.Contributors, span.Actor) {
			continue
		}
		i, _ := slices.BinarySearch(ends, span.Start+1)
		for i < len(ends) {
			if span.Order >= orders[i] {
				writers[i] = span.Actor
				orders[i] = span.Order
			}
			if ends[i] >= span.End {
				break
			}
			i++
		}
	}
	return writers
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
		authors, err = storedAuthors(*restore)
	} else {
		var writers map[int]Actor
		if live != nil {
			if len(live.Contributors) == 0 {
				return DocDetail{}, ErrValidation{Field: "contributors", Message: "missing writers"}
			}
			r.Contributors, err = json.Marshal(live.Contributors)
			if err != nil {
				return DocDetail{}, err
			}
			writers = live.blockWriters(r.Content)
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
	out.BlockAuthors = displayAuthors(authors)
	return out, nil
}

func BackfillDocHistory(ctx context.Context, pool *pgxpool.Pool) error {
	q := db.New(pool)
	ids, err := q.DocsNeedingHistoryBackfill(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			qt := q.WithTx(tx)
			d, err := qt.LockDocForWrite(ctx, db.LockDocForWriteParams{WorkspaceID: id.WorkspaceID, ID: id.DocID})
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			rows, err := qt.ListDocRevisions(ctx, db.ListDocRevisionsParams{WorkspaceID: id.WorkspaceID, DocID: id.DocID})
			if err != nil {
				return err
			}
			var prev db.DocRevision
			restored := make(map[int32]db.DocRevision, len(rows))
			for i := len(rows) - 1; i >= 0; i-- {
				r := rows[i]
				if r.BlockAuthors == nil {
					writer := BlockAuthor{Actor: Actor{Type: r.AuthorType, ID: r.AuthorID}, UpdatedAt: r.CreatedAt}
					if prev.Revision == 0 && r.Revision != 1 {
						writer.Actor = Actor{Type: d.CreatedByType, ID: d.CreatedByID}
					}
					authors, err := blockAuthors(prev, r.Content, writer, nil)
					if err != nil {
						return err
					}
					var target int32
					if _, scanErr := fmt.Sscanf(r.Summary, "Rollback to v%d", &target); scanErr == nil {
						if old, ok := restored[target]; ok && old.Content == r.Content {
							authors, err = storedAuthors(old)
							if err != nil {
								return err
							}
						}
					}
					if err = setRevisionMetadata(ctx, qt, &r, nil, authors); err != nil {
						return err
					}
				}
				prev = r
				restored[r.Revision] = r
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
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
	if source.Kind != "discussion" && source.Kind != "issue" {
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
					role = run.TriggerUserRole
				}
				ctx = WithViewer(ctx, user, role)
			}
			_, err = LoadIssue(ctx, q, db.Workspace{ID: r.WorkspaceID}, source.ID.String())
		case "discussion":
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
