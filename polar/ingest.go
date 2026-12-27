package polar

import (
	"context"
	"fmt"
	"strings"
	"time"

	"encore.app/ledger"
)

// Store is the persistence surface used by ingest.
type Store interface {
	InsertPolarPost(ctx context.Context, p ledger.PolarPost) error
	PolarPostExists(ctx context.Context, postID string) (bool, error)
	PolarRefExists(ctx context.Context, ref string) (bool, error)
	TouchPolarFeed(ctx context.Context, postID, source string, pollOK bool, pollErr string, xEnabled bool) error
}

// IngestResult is one stored decision.
type IngestResult struct {
	PostID string `json:"postId"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	Symbol string `json:"symbol,omitempty"`
	Side   string `json:"side,omitempty"`
	Ref    string `json:"ref,omitempty"`
}

// IngestBatch parses and persists original posts. Duplicate IDs stay skipped.
func IngestBatch(ctx context.Context, store Store, posts []Post, source string, now time.Time) ([]IngestResult, error) {
	if store == nil {
		return nil, fmt.Errorf("polar store unavailable")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	out := make([]IngestResult, 0, len(posts))
	var lastID string
	for _, p := range posts {
		p.Author = NormalizeAuthor(p.Author)
		res := IngestResult{PostID: p.ID}
		exists, err := store.PolarPostExists(ctx, p.ID)
		if err != nil {
			return out, err
		}
		if exists {
			res.Status = StatusSkipped
			res.Reason = ReasonDuplicatePost
			out = append(out, res)
			lastID = p.ID
			continue
		}
		dec := Parse(p, now)
		row := ledger.PolarPost{
			PostID: p.ID, Author: p.Author, CreatedAt: p.CreatedAt.UTC(), FullText: p.Text,
			Source: source, Status: dec.Status, Reason: dec.Reason,
		}
		if dec.Signal != nil {
			row.SignalRef = dec.Signal.Ref
			row.Coin = dec.Signal.Coin
			row.Symbol = dec.Signal.Symbol
			row.Side = dec.Signal.Side
			row.EntryPrice = dec.Signal.Entry
			row.TakeProfit = dec.Signal.TakeProfit
			row.StopLoss = dec.Signal.StopLoss
			row.Format = dec.Signal.Format
			res.Symbol = dec.Signal.Symbol
			res.Side = dec.Signal.Side
			res.Ref = dec.Signal.Ref
			if dec.Status == StatusAccepted && dec.Signal.Ref != "" {
				dup, rerr := store.PolarRefExists(ctx, dec.Signal.Ref)
				if rerr != nil {
					return out, rerr
				}
				if dup {
					row.Status = StatusSkipped
					row.Reason = ReasonDuplicateRef
					dec.Status = StatusSkipped
					dec.Reason = ReasonDuplicateRef
				}
			}
		}
		if err := store.InsertPolarPost(ctx, row); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "idx_polar_posts_signal_ref") || strings.Contains(strings.ToLower(err.Error()), "duplicate") {
				res.Status = StatusSkipped
				res.Reason = ReasonDuplicateRef
				out = append(out, res)
				continue
			}
			return out, err
		}
		res.Status = dec.Status
		res.Reason = dec.Reason
		out = append(out, res)
		lastID = p.ID
	}
	if err := store.TouchPolarFeed(ctx, lastID, source, true, "", false); err != nil {
		return out, err
	}
	return out, nil
}
