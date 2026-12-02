package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	db "baton/server/pkg/db/generated"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrDocHistoryPending = errors.New("Document history is being upgraded. Retry the write once the backfill completes.")

func historyTransaction(ctx context.Context, pool *pgxpool.Pool, fn func(*db.Queries) error) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout='3s'; SET LOCAL statement_timeout='30s'"); err != nil {
			return err
		}
		return fn(db.New(tx))
	})
}

func pendingHistoryDocs(ctx context.Context, pool *pgxpool.Pool) (int64, error) {
	var count int64
	err := historyTransaction(ctx, pool, func(q *db.Queries) error {
		var err error
		count, err = q.CountPendingHistoryDocs(ctx)
		return err
	})
	return count, err
}

func BackfillDocHistory(ctx context.Context, pool *pgxpool.Pool) error {
	count, err := pendingHistoryDocs(ctx, pool)
	if err != nil {
		return fmt.Errorf("count remaining docs (rerunning migrate up is safe): %w", err)
	}
	slog.Info("document history backfill; rerunning migrate up is safe", "docs_remaining", count)
	for {
		finished := false
		err = historyTransaction(ctx, pool, func(q *db.Queries) error {
			id, err := q.NextPendingHistoryDoc(ctx)
			if errors.Is(err, pgx.ErrNoRows) {
				finished = true
				return nil
			}
			if err != nil {
				return err
			}
			d, err := q.LockDocForWrite(ctx, db.LockDocForWriteParams{WorkspaceID: id.WorkspaceID, ID: id.DocID})
			if errors.Is(err, pgx.ErrNoRows) {
				pending, err := q.DocHistoryPending(ctx, db.DocHistoryPendingParams{WorkspaceID: id.WorkspaceID, DocID: id.DocID})
				if err == nil && pending {
					return fmt.Errorf("revision history has no document %s", id.DocID)
				}
				return err
			}
			if err != nil {
				return fmt.Errorf("lock doc %s: %w", id.DocID, err)
			}
			rows, err := q.DocHistoryBatch(ctx, db.DocHistoryBatchParams{WorkspaceID: id.WorkspaceID, DocID: id.DocID})
			if err != nil || len(rows) == 0 {
				return err
			}
			return writeHistoryBatch(ctx, q, d, rows)
		})
		if err != nil {
			remaining, countErr := pendingHistoryDocs(ctx, pool)
			if countErr != nil {
				return fmt.Errorf("backfill stopped (remaining doc count unavailable; rerunning migrate up is safe): %w", errors.Join(err, countErr))
			}
			return fmt.Errorf("backfill stopped (%d docs remaining; rerunning migrate up is safe): %w", remaining, err)
		}
		if finished {
			slog.Info("document history backfill complete", "docs_remaining", 0)
			return nil
		}
	}
}

func writeHistoryBatch(ctx context.Context, q *db.Queries, d db.Doc, rows []db.DocRevision) error {
	prev, err := q.PreviousRetainedRevision(ctx, db.PreviousRetainedRevisionParams{WorkspaceID: d.WorkspaceID, DocID: d.ID, Revision: rows[0].Revision})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	type update struct {
		Revision int32           `json:"revision"`
		Authors  json.RawMessage `json:"authors"`
	}
	updates := make([]update, 0, len(rows))
	processed := make(map[int32]db.DocRevision, len(rows))
	for _, r := range rows {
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
			if _, e := fmt.Sscanf(r.Summary, "Rollback to v%d", &target); e == nil && target < r.Revision {
				old, ok := processed[target]
				if !ok {
					old, err = q.GetDocRevision(ctx, db.GetDocRevisionParams{WorkspaceID: d.WorkspaceID, DocID: d.ID, Revision: target})
					if err != nil && !errors.Is(err, pgx.ErrNoRows) {
						return err
					}
					ok = err == nil
				}
				if ok && old.Content == r.Content {
					authors, err = revisionAuthors(old)
					if err != nil {
						return err
					}
				}
			}
			r.BlockAuthors, err = json.Marshal(authors)
			if err != nil {
				return err
			}
			updates = append(updates, update{r.Revision, r.BlockAuthors})
		}
		prev = r
		processed[r.Revision] = r
	}
	data, err := json.Marshal(updates)
	if err != nil {
		return err
	}
	return q.WriteDocHistoryBatch(ctx, db.WriteDocHistoryBatchParams{WorkspaceID: d.WorkspaceID, DocID: d.ID, Metadata: data})
}
