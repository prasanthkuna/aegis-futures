package aegis

import (
	"context"
	"strings"
	"time"

	"encore.app/config"
	"encore.app/ledger"
	"encore.app/polar"
	"encore.dev/beta/errs"
)

type PolarIngestPost struct {
	ID        string `json:"id"`
	Author    string `json:"author"`
	CreatedAt string `json:"createdAt"`
	Text      string `json:"text"`
}

type PolarIngestRequest struct {
	Posts            []PolarIngestPost `json:"posts"`
	Authorization    string            `header:"Authorization"`
	XAegisAdminToken string            `header:"X-Aegis-Admin-Token"`
}

type PolarIngestResponse struct {
	OK       bool                 `json:"ok"`
	Accepted int                  `json:"accepted"`
	Skipped  int                  `json:"skipped"`
	Results  []polar.IngestResult `json:"results"`
}

type PolarFeedResponse struct {
	Healthy        bool               `json:"healthy"`
	Reason         string             `json:"reason,omitempty"`
	Source         string             `json:"source,omitempty"`
	XPollEnabled   bool               `json:"xPollEnabled"`
	LastPostID     string             `json:"lastPostId,omitempty"`
	LastReceivedAt string             `json:"lastReceivedAt,omitempty"`
	LastPollAt     string             `json:"lastPollAt,omitempty"`
	LastError      string             `json:"lastError,omitempty"`
	PeakEquity     float64            `json:"peakEquity"`
	LastEquity     float64            `json:"lastEquity"`
	DrawdownHalted bool               `json:"drawdownHalted"`
	PendingPostID  string             `json:"pendingPostId,omitempty"`
	PendingSymbol  string             `json:"pendingSymbol,omitempty"`
	Posts          []ledger.PolarPost `json:"posts"`
	Strategy       string             `json:"strategy"`
	BacktestNote   string             `json:"backtestNote"`
}

//encore:api public method=POST path=/signals/polar/ingest
func (s *Service) PolarIngest(ctx context.Context, req *PolarIngestRequest) (*PolarIngestResponse, error) {
	if req == nil {
		return nil, &errs.Error{Code: errs.InvalidArgument, Message: "posts required"}
	}
	if err := requireAdmin(req.Authorization, req.XAegisAdminToken); err != nil {
		return nil, err
	}
	if len(req.Posts) == 0 {
		return nil, &errs.Error{Code: errs.InvalidArgument, Message: "posts required"}
	}
	if len(req.Posts) > 50 {
		return nil, &errs.Error{Code: errs.InvalidArgument, Message: "batch limit is 50 posts"}
	}
	posts := make([]polar.Post, 0, len(req.Posts))
	for _, p := range req.Posts {
		created, err := time.Parse(time.RFC3339, strings.TrimSpace(p.CreatedAt))
		if err != nil {
			created, err = time.Parse(time.RFC3339Nano, strings.TrimSpace(p.CreatedAt))
		}
		if err != nil {
			return nil, &errs.Error{Code: errs.InvalidArgument, Message: "createdAt must be RFC3339"}
		}
		posts = append(posts, polar.Post{
			ID: strings.TrimSpace(p.ID), Author: p.Author, CreatedAt: created.UTC(), Text: p.Text,
		})
	}
	results, err := polar.IngestBatch(ctx, s.rt.Ledger, posts, "ingest", time.Now().UTC())
	if err != nil {
		return nil, err
	}
	out := &PolarIngestResponse{OK: true, Results: results}
	for _, r := range results {
		if r.Status == polar.StatusAccepted {
			out.Accepted++
		} else {
			out.Skipped++
		}
	}
	return out, nil
}

//encore:api public method=GET path=/signals/polar/feed
func (s *Service) PolarFeed(ctx context.Context, h *AdminAuth) (*PolarFeedResponse, error) {
	if err := h.readCheck(); err != nil {
		return nil, err
	}
	rtState, err := s.rt.Ledger.LoadPolarRuntime(ctx)
	if err != nil {
		return nil, err
	}
	posts, err := s.rt.Ledger.ListPolarPosts(ctx, 50)
	if err != nil {
		return nil, err
	}
	if posts == nil {
		posts = []ledger.PolarPost{}
	}
	healthy, reason := s.rt.PolarFeedStatus(ctx)
	out := &PolarFeedResponse{
		Healthy: healthy, Reason: reason, Source: rtState.FeedSource,
		XPollEnabled: xBearerToken() != "", LastPostID: rtState.LastPostID,
		LastError: rtState.LastError, PeakEquity: rtState.PeakEquity, LastEquity: rtState.LastEquity,
		Posts: posts, Strategy: "Polar Short",
		BacktestNote: "Backtest only: from $500, November 2026 ended at $1,260 (8 trades, data from Nov 14) and December 1–26 at $1,180 (31 trades, 32.4% drawdown). These are backtests, not live results.",
	}
	if halted, _ := s.rt.PolarDrawdownHalted(ctx); halted {
		out.DrawdownHalted = true
	}
	if rtState.LastReceivedAt != nil {
		out.LastReceivedAt = rtState.LastReceivedAt.UTC().Format(time.RFC3339)
	}
	if rtState.LastPollAt != nil {
		out.LastPollAt = rtState.LastPollAt.UTC().Format(time.RFC3339)
	}
	if pending, err := s.rt.Ledger.LoadPolarPending(ctx); err == nil && pending != nil {
		out.PendingPostID = pending.PostID
		out.PendingSymbol = pending.Symbol
	}
	return out, nil
}

func (s *Service) pollXLoop(ctx context.Context) {
	client := &polar.XClient{Bearer: xBearerToken()}
	t := time.NewTicker(config.PolarPollInterval)
	defer t.Stop()
	s.pollXOnce(ctx, client)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.pollXOnce(ctx, client)
		}
	}
}

func (s *Service) pollXOnce(ctx context.Context, client *polar.XClient) {
	if s == nil || s.rt == nil || s.rt.Ledger == nil {
		return
	}
	pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	posts, err := client.FetchOriginals(pctx)
	if err != nil {
		_ = s.rt.Ledger.TouchPolarPoll(pctx, false, err.Error())
		return
	}
	if _, err := polar.IngestBatch(pctx, s.rt.Ledger, posts, "x_poll", time.Now().UTC()); err != nil {
		_ = s.rt.Ledger.TouchPolarPoll(pctx, false, err.Error())
		return
	}
	_ = s.rt.Ledger.TouchPolarPoll(pctx, true, "")
}
