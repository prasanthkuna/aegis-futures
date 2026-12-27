package ledger

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// PolarPost is a persisted ingest/poll decision.
type PolarPost struct {
	PostID        string     `json:"postId"`
	Author        string     `json:"author"`
	CreatedAt     time.Time  `json:"createdAt"`
	FullText      string     `json:"fullText"`
	ReceivedAt    time.Time  `json:"receivedAt"`
	Source        string     `json:"source"`
	Status        string     `json:"status"`
	Reason        string     `json:"reason"`
	SignalRef     string     `json:"signalRef"`
	Coin          string     `json:"coin"`
	Symbol        string     `json:"symbol"`
	Side          string     `json:"side"`
	EntryPrice    float64    `json:"entryPrice"`
	TakeProfit    float64    `json:"takeProfit"`
	StopLoss      float64    `json:"stopLoss"`
	Format        string     `json:"format"`
	ProcessedAt   *time.Time `json:"processedAt,omitempty"`
	ProcessReason string     `json:"processReason,omitempty"`
}

// PolarPending is the single working Polar entry.
type PolarPending struct {
	PostID          string
	SignalRef       string
	Symbol          string
	Side            string
	EntryPrice      float64
	TakeProfit      float64
	StopLoss        float64
	Quantity        float64
	FilledQty       float64
	FilledPx        float64
	ClientOrderID   string
	ExchangeOrderID int64
	Status          string
	PostedAt        time.Time
	ExpiresAt       time.Time
}

// PolarRuntime is persisted feed and equity state.
type PolarRuntime struct {
	PeakEquity     float64
	LastEquity     float64
	LastPostID     string
	LastReceivedAt *time.Time
	LastPollAt     *time.Time
	LastPollOK     bool
	LastError      string
	FeedSource     string
	XPollEnabled   bool
}

func (s *Store) InsertPolarPost(ctx context.Context, p PolarPost) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("ledger unavailable")
	}
	return s.db.Exec(ctx, `
		INSERT INTO polar_posts (
			post_id, author, created_at, full_text, received_at, source, status, reason,
			signal_ref, coin, symbol, side, entry_price, take_profit, stop_loss, format
		) VALUES ($1,$2,$3,$4,NOW(),$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
		ON CONFLICT (post_id) DO NOTHING
	`, p.PostID, p.Author, p.CreatedAt.UTC(), p.FullText, p.Source, p.Status, p.Reason,
		p.SignalRef, p.Coin, p.Symbol, p.Side, p.EntryPrice, p.TakeProfit, p.StopLoss, p.Format)
}

func (s *Store) PolarPostExists(ctx context.Context, postID string) (bool, error) {
	var n int
	err := s.db.QueryRow(ctx, `SELECT COUNT(*) FROM polar_posts WHERE post_id = $1`, postID).Scan(&n)
	return n > 0, err
}

func (s *Store) PolarRefExists(ctx context.Context, ref string) (bool, error) {
	if strings.TrimSpace(ref) == "" {
		return false, nil
	}
	var n int
	err := s.db.QueryRow(ctx, `SELECT COUNT(*) FROM polar_posts WHERE signal_ref = $1`, ref).Scan(&n)
	return n > 0, err
}

func (s *Store) ListPolarPosts(ctx context.Context, limit int) ([]PolarPost, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.Query(ctx, `
		SELECT post_id, author, created_at, full_text, received_at, source, status, reason,
			signal_ref, coin, symbol, side, entry_price, take_profit, stop_loss, format,
			processed_at, process_reason
		FROM polar_posts
		ORDER BY received_at DESC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PolarPost
	for rows.Next() {
		var p PolarPost
		var processed sql.NullTime
		if err := rows.Scan(&p.PostID, &p.Author, &p.CreatedAt, &p.FullText, &p.ReceivedAt, &p.Source, &p.Status, &p.Reason,
			&p.SignalRef, &p.Coin, &p.Symbol, &p.Side, &p.EntryPrice, &p.TakeProfit, &p.StopLoss, &p.Format,
			&processed, &p.ProcessReason); err != nil {
			return nil, err
		}
		if processed.Valid {
			t := processed.Time.UTC()
			p.ProcessedAt = &t
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) NextAcceptedPolar(ctx context.Context) (*PolarPost, error) {
	var p PolarPost
	err := s.db.QueryRow(ctx, `
		SELECT post_id, author, created_at, full_text, received_at, source, status, reason,
			signal_ref, coin, symbol, side, entry_price, take_profit, stop_loss, format
		FROM polar_posts
		WHERE status = 'accepted' AND processed_at IS NULL
		ORDER BY created_at ASC
		LIMIT 1
	`).Scan(&p.PostID, &p.Author, &p.CreatedAt, &p.FullText, &p.ReceivedAt, &p.Source, &p.Status, &p.Reason,
		&p.SignalRef, &p.Coin, &p.Symbol, &p.Side, &p.EntryPrice, &p.TakeProfit, &p.StopLoss, &p.Format)
	if err != nil {
		if isNoRows(err) {
			return nil, nil
		}
		return nil, err
	}
	return &p, nil
}

func (s *Store) MarkPolarProcessed(ctx context.Context, postID, reason string) error {
	return s.db.Exec(ctx, `
		UPDATE polar_posts SET processed_at = NOW(), process_reason = $2 WHERE post_id = $1
	`, postID, reason)
}

func (s *Store) SavePolarPending(ctx context.Context, p PolarPending) error {
	return s.db.Exec(ctx, `
		INSERT INTO polar_pending (
			id, post_id, signal_ref, symbol, side, entry_price, take_profit, stop_loss,
			quantity, filled_qty, filled_px, client_order_id, exchange_order_id, status,
			posted_at, expires_at, updated_at
		) VALUES ('current',$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,NOW())
		ON CONFLICT (id) DO UPDATE SET
			post_id = EXCLUDED.post_id, signal_ref = EXCLUDED.signal_ref, symbol = EXCLUDED.symbol,
			side = EXCLUDED.side, entry_price = EXCLUDED.entry_price, take_profit = EXCLUDED.take_profit,
			stop_loss = EXCLUDED.stop_loss, quantity = EXCLUDED.quantity, filled_qty = EXCLUDED.filled_qty,
			filled_px = EXCLUDED.filled_px, client_order_id = EXCLUDED.client_order_id,
			exchange_order_id = EXCLUDED.exchange_order_id, status = EXCLUDED.status,
			posted_at = EXCLUDED.posted_at, expires_at = EXCLUDED.expires_at, updated_at = NOW()
	`, p.PostID, p.SignalRef, p.Symbol, p.Side, p.EntryPrice, p.TakeProfit, p.StopLoss,
		p.Quantity, p.FilledQty, p.FilledPx, p.ClientOrderID, p.ExchangeOrderID, p.Status,
		p.PostedAt.UTC(), p.ExpiresAt.UTC())
}

func (s *Store) LoadPolarPending(ctx context.Context) (*PolarPending, error) {
	var p PolarPending
	err := s.db.QueryRow(ctx, `
		SELECT post_id, signal_ref, symbol, side, entry_price, take_profit, stop_loss,
			quantity, filled_qty, filled_px, client_order_id, exchange_order_id, status,
			posted_at, expires_at
		FROM polar_pending WHERE id = 'current'
	`).Scan(&p.PostID, &p.SignalRef, &p.Symbol, &p.Side, &p.EntryPrice, &p.TakeProfit, &p.StopLoss,
		&p.Quantity, &p.FilledQty, &p.FilledPx, &p.ClientOrderID, &p.ExchangeOrderID, &p.Status,
		&p.PostedAt, &p.ExpiresAt)
	if err != nil {
		if isNoRows(err) {
			return nil, nil
		}
		return nil, err
	}
	return &p, nil
}

func (s *Store) ClearPolarPending(ctx context.Context) error {
	return s.db.Exec(ctx, `DELETE FROM polar_pending WHERE id = 'current'`)
}

func (s *Store) LoadPolarRuntime(ctx context.Context) (PolarRuntime, error) {
	var r PolarRuntime
	var lastRecv, lastPoll sql.NullTime
	err := s.db.QueryRow(ctx, `
		SELECT peak_equity, last_equity, last_post_id, last_received_at, last_poll_at,
			last_poll_ok, last_error, feed_source, x_poll_enabled
		FROM polar_runtime WHERE id = 'default'
	`).Scan(&r.PeakEquity, &r.LastEquity, &r.LastPostID, &lastRecv, &lastPoll,
		&r.LastPollOK, &r.LastError, &r.FeedSource, &r.XPollEnabled)
	if err != nil {
		if isNoRows(err) {
			return PolarRuntime{PeakEquity: 500, LastEquity: 500}, nil
		}
		return r, err
	}
	if lastRecv.Valid {
		t := lastRecv.Time.UTC()
		r.LastReceivedAt = &t
	}
	if lastPoll.Valid {
		t := lastPoll.Time.UTC()
		r.LastPollAt = &t
	}
	if r.PeakEquity <= 0 {
		r.PeakEquity = 500
	}
	return r, nil
}

func (s *Store) SavePolarRuntime(ctx context.Context, r PolarRuntime) error {
	return s.db.Exec(ctx, `
		INSERT INTO polar_runtime (
			id, peak_equity, last_equity, last_post_id, last_received_at, last_poll_at,
			last_poll_ok, last_error, feed_source, x_poll_enabled, updated_at
		) VALUES ('default',$1,$2,$3,$4,$5,$6,$7,$8,$9,NOW())
		ON CONFLICT (id) DO UPDATE SET
			peak_equity = EXCLUDED.peak_equity, last_equity = EXCLUDED.last_equity,
			last_post_id = EXCLUDED.last_post_id, last_received_at = EXCLUDED.last_received_at,
			last_poll_at = EXCLUDED.last_poll_at, last_poll_ok = EXCLUDED.last_poll_ok,
			last_error = EXCLUDED.last_error, feed_source = EXCLUDED.feed_source,
			x_poll_enabled = EXCLUDED.x_poll_enabled, updated_at = NOW()
	`, r.PeakEquity, r.LastEquity, r.LastPostID, r.LastReceivedAt, r.LastPollAt,
		r.LastPollOK, r.LastError, r.FeedSource, r.XPollEnabled)
}

func (s *Store) TouchPolarFeed(ctx context.Context, postID, source string, pollOK bool, pollErr string, xEnabled bool) error {
	rt, err := s.LoadPolarRuntime(ctx)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if postID != "" {
		rt.LastPostID = postID
		rt.LastReceivedAt = &now
	}
	if source != "" {
		rt.FeedSource = source
	}
	if xEnabled {
		rt.XPollEnabled = true
	}
	_ = pollOK
	_ = pollErr
	return s.SavePolarRuntime(ctx, rt)
}

func (s *Store) TouchPolarPoll(ctx context.Context, ok bool, pollErr string) error {
	rt, err := s.LoadPolarRuntime(ctx)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	rt.LastPollAt = &now
	rt.LastPollOK = ok
	rt.LastError = pollErr
	rt.XPollEnabled = true
	rt.FeedSource = "x_poll"
	return s.SavePolarRuntime(ctx, rt)
}

func (s *Store) PolarClosedNetPnL(ctx context.Context) (float64, error) {
	var net sql.NullFloat64
	err := s.db.QueryRow(ctx, `
		SELECT COALESCE(SUM(net_pnl), 0) FROM trades
		WHERE playbook IN ('POLAR_SIGNAL', 'POLAR_SHORT') AND exit_time IS NOT NULL
	`).Scan(&net)
	if err != nil {
		return 0, err
	}
	if !net.Valid {
		return 0, nil
	}
	return net.Float64, nil
}
