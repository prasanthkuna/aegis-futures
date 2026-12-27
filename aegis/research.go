package aegis

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"encore.app/config"
	"encore.app/model"
)

type StrategyRadarRow struct {
	Symbol         string            `json:"symbol"`
	Playbook       string            `json:"playbook"`
	Cohort         string            `json:"cohort"`
	Side           string            `json:"side"`
	Readiness      int               `json:"readiness"`
	RuleChecks     []model.RuleCheck `json:"ruleChecks"`
	QuoteVolume24h float64           `json:"quoteVolume24h"`
	SpreadBps      float64           `json:"spreadBps"`
	ATR            float64           `json:"atr"`
	BlockReason    string            `json:"blockReason"`
	WaitReason     string            `json:"waitReason"`
	NextBarCheck   time.Time         `json:"nextBarCheck"`
	Price          float64           `json:"price"`
	Triggered      bool              `json:"triggered"`
}

type StrategyRadarResponse struct {
	Items            []StrategyRadarRow `json:"items"`
	GeneratedAt      time.Time          `json:"generatedAt"`
	UniverseSize     int                `json:"universeSize"`
	MaxOpenPositions int                `json:"maxOpenPositions"`
	Demo             bool               `json:"demo"`
}

//encore:api public method=GET path=/strategy/radar
func (s *Service) StrategyRadar(ctx context.Context, h *AdminAuth) (*StrategyRadarResponse, error) {
	if err := h.readCheck(); err != nil {
		return nil, err
	}
	out := s.rankSignals(ctx)
	if config.IsPolarMode() && len(out.Universe) == 0 {
		for _, sym := range config.PolarUniverse {
			out.Universe = append(out.Universe, model.ProSignal{Symbol: sym, Playbook: config.PolarPlaybook, BlockReason: "await_polar_short"})
		}
		out.Heartbeat.UniverseSize = len(out.Universe)
	}
	items := make([]StrategyRadarRow, 0, len(out.Universe))
	for _, sig := range out.Universe {
		reason := sig.BlockReason
		if reason == "" {
			reason = sig.WaitReason
		}
		items = append(items, StrategyRadarRow{
			Symbol: sig.Symbol, Playbook: sig.Playbook, Cohort: sig.Cohort,
			Side: string(sig.Side), Readiness: sig.Readiness, RuleChecks: sig.RuleChecks,
			QuoteVolume24h: sig.QuoteVol24, SpreadBps: sig.SpreadBps, ATR: sig.Extra.ATR,
			BlockReason: reason, WaitReason: sig.WaitReason, NextBarCheck: sig.NextBarCheck,
			Price: sig.Price, Triggered: sig.PlaybookTriggered,
		})
	}
	return &StrategyRadarResponse{
		Items: items, GeneratedAt: out.Heartbeat.LastScanAt,
		UniverseSize: out.Heartbeat.UniverseSize, MaxOpenPositions: config.Live.Get().MaxOpenPositions,
		Demo: useTestnet(),
	}, nil
}

type TournamentAPIResponse struct {
	Available   bool            `json:"available"`
	Reason      string          `json:"reason,omitempty"`
	Source      string          `json:"source,omitempty"`
	Report      json.RawMessage `json:"report,omitempty"`
	Candidates  []string        `json:"candidates"`
	Decision    string          `json:"decision,omitempty"`
	GeneratedAt string          `json:"generatedAt,omitempty"`
}

var tournamentCandidateIDs = []string{
	"c1_btc_s4_squeeze",
	"c2_btc_squeeze_flow",
	"c3_donchian_4h",
	"c4_ema200_rsi",
	"c5_no_trade",
}

func tournamentReportPaths() []string {
	var paths []string
	if v := strings.TrimSpace(os.Getenv("AEGIS_TOURNAMENT_REPORT")); v != "" {
		paths = append(paths, v)
	}
	paths = append(paths,
		"backtest/reports/tournament_btcusdt.json",
		"reports/tournament_btcusdt.json",
		"tournament_btcusdt.json",
	)
	return paths
}

//encore:api public method=GET path=/research/tournament
func (s *Service) ResearchTournament(ctx context.Context, h *AdminAuth) (*TournamentAPIResponse, error) {
	if err := h.readCheck(); err != nil {
		return nil, err
	}
	_ = ctx
	_ = s
	out := &TournamentAPIResponse{Candidates: tournamentCandidateIDs}
	if body := embeddedTournamentReport; len(body) > 0 && json.Valid(body) {
		var meta struct {
			GeneratedAt time.Time         `json:"generated_at"`
			Candidates  []json.RawMessage `json:"candidates"`
			Decision    struct {
				FundingRecommendation string `json:"funding_recommendation"`
			} `json:"decision"`
		}
		if err := json.Unmarshal(body, &meta); err == nil && !meta.GeneratedAt.IsZero() && len(meta.Candidates) > 0 {
			out.Available = true
			out.Source = "embedded:tournament_btcusdt.json"
			out.Report = body
			out.Decision = meta.Decision.FundingRecommendation
			out.GeneratedAt = meta.GeneratedAt.UTC().Format(time.RFC3339)
			return out, nil
		}
	}
	for _, p := range tournamentReportPaths() {
		body, err := os.ReadFile(p)
		if err != nil {
			if abs, aerr := filepath.Abs(p); aerr == nil {
				body, err = os.ReadFile(abs)
			}
		}
		if err != nil || len(body) == 0 {
			continue
		}
		if !json.Valid(body) {
			continue
		}
		var meta struct {
			GeneratedAt time.Time         `json:"generated_at"`
			Candidates  []json.RawMessage `json:"candidates"`
			Decision    struct {
				FundingRecommendation string `json:"funding_recommendation"`
			} `json:"decision"`
		}
		if err := json.Unmarshal(body, &meta); err != nil || meta.GeneratedAt.IsZero() || len(meta.Candidates) == 0 {
			continue
		}
		out.Available = true
		out.Source = p
		out.Report = body
		out.Decision = meta.Decision.FundingRecommendation
		if !meta.GeneratedAt.IsZero() {
			out.GeneratedAt = meta.GeneratedAt.UTC().Format(time.RFC3339)
		}
		return out, nil
	}
	out.Available = false
	out.Reason = "No tournament report file is present. Run the research tournament to generate real scorecard numbers; this endpoint never fabricates results."
	return out, nil
}

type CohortRollup struct {
	Cohort   string  `json:"cohort"`
	Trades   int     `json:"trades"`
	Wins     int     `json:"wins"`
	NetPnL   float64 `json:"netPnl"`
	Fees     float64 `json:"fees"`
	Funding  float64 `json:"funding"`
	GrossPnL float64 `json:"grossPnl"`
	AvgR     float64 `json:"avgR"`
}

type AttributionResponse struct {
	Mode           string                    `json:"mode"`
	CoreValidated  CohortRollup              `json:"coreValidated"`
	DemoSoak       CohortRollup              `json:"demoSoak"`
	Ledger         model.PnLBucket           `json:"ledger"`
	Exchange       model.PnLBucket           `json:"exchange"`
	Reconciliation model.ReconciliationDelta `json:"reconciliation"`
}

//encore:api public method=GET path=/dashboard/attribution
func (s *Service) DashboardAttribution(ctx context.Context, h *AdminAuth) (*AttributionResponse, error) {
	if err := h.readCheck(); err != nil {
		return nil, err
	}
	sum, err := s.DashboardSummary(ctx, h)
	if err != nil {
		return nil, err
	}
	mode := "live"
	if paperModeEnabled() {
		mode = "paper"
	}
	out := &AttributionResponse{
		Mode: sum.Mode, Ledger: sum.Ledger, Exchange: sum.Exchange, Reconciliation: sum.Reconciliation,
		CoreValidated: CohortRollup{Cohort: config.CohortCoreValidated},
		DemoSoak:      CohortRollup{Cohort: config.CohortDemoSoak},
	}
	rows, err := db.Query(ctx, `
		SELECT COALESCE(NULLIF(cohort,''), ''), COALESCE(SUM(net_pnl),0), COALESCE(SUM(fees),0), COALESCE(SUM(funding),0),
			COALESCE(SUM(gross_pnl),0), COUNT(*)::int,
			COUNT(*) FILTER (WHERE net_pnl > 0)::int,
			COALESCE(AVG(r_multiple),0)
		FROM trades WHERE exit_time IS NOT NULL AND mode = $1
		GROUP BY 1
	`, mode)
	if err != nil {
		return out, nil
	}
	defer rows.Close()
	for rows.Next() {
		var cohort string
		var net, fees, funding, gross, avgR float64
		var n, wins int
		if err := rows.Scan(&cohort, &net, &fees, &funding, &gross, &n, &wins, &avgR); err != nil {
			continue
		}
		if cohort == "" {
			continue
		}
		dst := &out.DemoSoak
		if cohort == config.CohortCoreValidated {
			dst = &out.CoreValidated
		}
		prevN := dst.Trades
		dst.Trades += n
		dst.Wins += wins
		dst.NetPnL += net
		dst.Fees += fees
		dst.Funding += funding
		dst.GrossPnL += gross
		if dst.Trades > 0 {
			dst.AvgR = (dst.AvgR*float64(prevN) + avgR*float64(n)) / float64(dst.Trades)
		}
	}
	return out, nil
}
