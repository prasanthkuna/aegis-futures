package ledger

import (
	"context"
	"database/sql"
	"time"

	"encore.app/risk"
)

type Store struct {
	db SQL
}

func NewSQL(db SQL) *Store {
	return &Store{db: db}
}

type OpenPosition struct {
	ID                   int64
	Symbol               string
	Side                 string
	Quantity             float64
	RemainingQty         float64
	EntryPrice           float64
	Leverage             int
	StopPrice            float64
	TakeProfitPrice      float64
	Status               string
	HasStop              bool
	StopOrderID          int64
	TPOrderID            int64
	Playbook             string
	Paper                bool
	RiskUSD              float64
	Fees                 float64
	Unprotected          bool
	OpenedAt             time.Time
	ExitPrice            float64
	RealizedPnL          float64
	ExitFees             float64
	ExitReason           string
	Funding              float64
	ClosedAt             time.Time
	ReconciliationStatus string
	ProvisionalExitPrice float64
	ProvisionalPnL       float64
}

type ClosedTrade struct {
	Symbol               string
	Side                 string
	EntryTime            time.Time
	ExitTime             time.Time
	EntryPrice           float64
	ExitPrice            float64
	Quantity             float64
	Leverage             int
	GrossPnL             float64
	Fees                 float64
	NetPnL               float64
	RMultiple            float64
	ExitReason           string
	Playbook             string
	Session              string
	Mode                 string
	Funding              float64
	ReconciliationStatus string
}

func (s *Store) InsertRiskEvent(ctx context.Context, severity, typ, symbol, message, action string) error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Exec(ctx, `
		INSERT INTO risk_events (severity, type, symbol, message, action_taken)
		VALUES ($1, $2, $3, $4, $5)
	`, severity, typ, symbol, message, action)
}

func (s *Store) InsertMissedTrade(ctx context.Context, symbol, side string, score float64, reason string) error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Exec(ctx, `
		INSERT INTO missed_trades (symbol, side, trade_score, reason)
		VALUES ($1, $2, $3, $4)
	`, symbol, side, score, reason)
}

func (s *Store) InsertSetupScore(ctx context.Context, symbol string, score, vol, cvd, st, ctxC, depth, sess float64, decision, reason, side string) error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Exec(ctx, `
		INSERT INTO setup_scores (
			symbol, trade_score, volume_component, cvd_component, structure_component,
			context_component, depth_component, session_component, decision, reason, side_hint
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
	`, symbol, score, vol, cvd, st, ctxC, depth, sess, decision, reason, side)
}

func (s *Store) LogState(ctx context.Context, runID int64, from, to, reason string) error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Exec(ctx, `
		INSERT INTO bot_state_log (bot_run_id, from_state, to_state, reason)
		VALUES ($1, $2, $3, $4)
	`, runID, from, to, reason)
}

func (s *Store) RealizedPnLSummary(ctx context.Context) (today, week, fees float64, err error) {
	return s.RealizedPnLSummaryMode(ctx, "")
}

func (s *Store) RealizedPnLSummaryMode(ctx context.Context, mode string) (today, week, fees float64, err error) {
	if s == nil || s.db == nil {
		return 0, 0, 0, nil
	}
	if mode == "" {
		err = s.db.QueryRow(ctx, `
			SELECT
				COALESCE(SUM(net_pnl) FILTER (WHERE exit_time >= date_trunc('day', NOW() AT TIME ZONE 'UTC')), 0),
				COALESCE(SUM(net_pnl) FILTER (WHERE exit_time >= date_trunc('week', NOW() AT TIME ZONE 'UTC')), 0),
				COALESCE(SUM(fees), 0)
			FROM trades WHERE exit_time IS NOT NULL AND COALESCE(reconciliation_status, 'verified') IN ('', 'verified', 'VERIFIED')
		`).Scan(&today, &week, &fees)
		return
	}
	err = s.db.QueryRow(ctx, `
		SELECT
			COALESCE(SUM(net_pnl) FILTER (WHERE exit_time >= date_trunc('day', NOW() AT TIME ZONE 'UTC')), 0),
			COALESCE(SUM(net_pnl) FILTER (WHERE exit_time >= date_trunc('week', NOW() AT TIME ZONE 'UTC')), 0),
			COALESCE(SUM(fees), 0)
		FROM trades WHERE exit_time IS NOT NULL AND mode = $1
			AND COALESCE(reconciliation_status, 'verified') IN ('', 'verified', 'VERIFIED')
	`, mode).Scan(&today, &week, &fees)
	return
}

func (s *Store) CumulativeNetPnL(ctx context.Context, mode string) (net, fees, funding float64, err error) {
	if s == nil || s.db == nil {
		return 0, 0, 0, nil
	}
	if mode == "" {
		err = s.db.QueryRow(ctx, `
			SELECT COALESCE(SUM(net_pnl),0), COALESCE(SUM(fees),0), COALESCE(SUM(funding),0)
			FROM trades WHERE exit_time IS NOT NULL
				AND COALESCE(reconciliation_status, 'verified') IN ('', 'verified', 'VERIFIED')
		`).Scan(&net, &fees, &funding)
		return
	}
	err = s.db.QueryRow(ctx, `
		SELECT COALESCE(SUM(net_pnl),0), COALESCE(SUM(fees),0), COALESCE(SUM(funding),0)
		FROM trades WHERE exit_time IS NOT NULL AND mode = $1
			AND COALESCE(reconciliation_status, 'verified') IN ('', 'verified', 'VERIFIED')
	`, mode).Scan(&net, &fees, &funding)
	return
}

func (s *Store) SaveControl(ctx context.Context, snap risk.Snapshot) error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Exec(ctx, `
		INSERT INTO bot_control (
			id, kill_switch, paused, daily_pnl, weekly_pnl, trades_today, consecutive_losses,
			last_daily_reset, last_weekly_reset, state_mismatch, updated_at
		) VALUES ('default', $1,$2,$3,$4,$5,$6,$7,$8,$9, NOW())
		ON CONFLICT (id) DO UPDATE SET
			kill_switch = EXCLUDED.kill_switch,
			paused = EXCLUDED.paused,
			daily_pnl = EXCLUDED.daily_pnl,
			weekly_pnl = EXCLUDED.weekly_pnl,
			trades_today = EXCLUDED.trades_today,
			consecutive_losses = EXCLUDED.consecutive_losses,
			last_daily_reset = EXCLUDED.last_daily_reset,
			last_weekly_reset = EXCLUDED.last_weekly_reset,
			state_mismatch = EXCLUDED.state_mismatch,
			updated_at = NOW()
	`, snap.KillSwitch, snap.Paused, snap.DailyPnL, snap.WeeklyPnL, snap.TradesToday,
		snap.ConsecutiveLosses, snap.LastDailyReset, snap.LastWeeklyReset, snap.StateMismatch)
}

func (s *Store) LoadControl(ctx context.Context) (risk.Snapshot, error) {
	var snap risk.Snapshot
	if s == nil || s.db == nil {
		return snap, sql.ErrNoRows
	}
	err := s.db.QueryRow(ctx, `
		SELECT kill_switch, paused, daily_pnl, weekly_pnl, trades_today, consecutive_losses,
			last_daily_reset, last_weekly_reset, state_mismatch
		FROM bot_control WHERE id = 'default'
	`).Scan(&snap.KillSwitch, &snap.Paused, &snap.DailyPnL, &snap.WeeklyPnL, &snap.TradesToday,
		&snap.ConsecutiveLosses, &snap.LastDailyReset, &snap.LastWeeklyReset, &snap.StateMismatch)
	return snap, err
}

func (s *Store) SaveOpenPosition(ctx context.Context, p OpenPosition) (int64, error) {
	if s == nil || s.db == nil {
		return p.ID, nil
	}
	status := p.Status
	if status == "" {
		status = "open"
	}
	if p.ID > 0 {
		err := s.db.Exec(ctx, `
			UPDATE positions SET
				quantity=$2, remaining_qty=$3, entry_price=$4, leverage=$5, stop_price=$6,
				take_profit_price=$7, status=$8, has_stop=$9, stop_order_id=$10, tp_order_id=$11,
				playbook=$12, paper=$13, risk_usd=$14, fees=$15, unprotected=$16
			WHERE id=$1
		`, p.ID, p.Quantity, p.RemainingQty, p.EntryPrice, p.Leverage, p.StopPrice,
			p.TakeProfitPrice, status, p.HasStop, p.StopOrderID, p.TPOrderID,
			p.Playbook, p.Paper, p.RiskUSD, p.Fees, p.Unprotected)
		return p.ID, err
	}
	var id int64
	err := s.db.QueryRow(ctx, `
		INSERT INTO positions (
			symbol, side, quantity, remaining_qty, entry_price, leverage, stop_price, take_profit_price,
			status, has_stop, stop_order_id, tp_order_id, playbook, paper, risk_usd, fees, unprotected
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
		RETURNING id
	`, p.Symbol, p.Side, p.Quantity, p.RemainingQty, p.EntryPrice, p.Leverage, p.StopPrice, p.TakeProfitPrice,
		status, p.HasStop, p.StopOrderID, p.TPOrderID, p.Playbook, p.Paper, p.RiskUSD, p.Fees, p.Unprotected).Scan(&id)
	return id, err
}

func (s *Store) LoadOpenPosition(ctx context.Context) (*OpenPosition, error) {
	return s.loadOpenPosition(ctx, nil)
}

func (s *Store) LoadOpenPositionForMode(ctx context.Context, paper bool) (*OpenPosition, error) {
	return s.loadOpenPosition(ctx, &paper)
}

func (s *Store) loadOpenPosition(ctx context.Context, paper *bool) (*OpenPosition, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	var p OpenPosition
	var rem sql.NullFloat64
	var stopID, tpID sql.NullInt64
	var playbook sql.NullString
	query := `
		SELECT id, symbol, side, quantity, remaining_qty, entry_price, leverage, stop_price, take_profit_price,
			status, has_stop, stop_order_id, tp_order_id, playbook, paper, risk_usd, fees, unprotected, opened_at
		FROM positions
		WHERE status IN ('open', 'unprotected', 'flattening', 'reconciling')`
	args := []any{}
	if paper != nil {
		query += ` AND paper = $1`
		args = append(args, *paper)
	}
	query += ` ORDER BY opened_at DESC LIMIT 1`
	err := s.db.QueryRow(ctx, query, args...).Scan(&p.ID, &p.Symbol, &p.Side, &p.Quantity, &rem, &p.EntryPrice, &p.Leverage, &p.StopPrice, &p.TakeProfitPrice,
		&p.Status, &p.HasStop, &stopID, &tpID, &playbook, &p.Paper, &p.RiskUSD, &p.Fees, &p.Unprotected, &p.OpenedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if rem.Valid {
		p.RemainingQty = rem.Float64
	} else {
		p.RemainingQty = p.Quantity
	}
	if stopID.Valid {
		p.StopOrderID = stopID.Int64
	}
	if tpID.Valid {
		p.TPOrderID = tpID.Int64
	}
	if playbook.Valid {
		p.Playbook = playbook.String
	}
	return &p, nil
}

func (s *Store) ClosePosition(ctx context.Context, id int64, status string) error {
	return s.ClosePositionDetailed(ctx, id, status, 0, 0, 0, 0, "")
}

func (s *Store) ClosePositionDetailed(ctx context.Context, id int64, status string, exitPx, realized, fees, funding float64, reason string) error {
	if s == nil || s.db == nil {
		return sql.ErrConnDone
	}
	if status == "" {
		status = "closed"
	}
	recon := "verified"
	if status == "reconciling" {
		recon = "reconciling"
	}
	return s.db.Exec(ctx, `
		UPDATE positions SET
			status=$2, closed_at=NOW(), remaining_qty=0,
			exit_price=$3, realized_pnl=$4, exit_fees=$5, exit_reason=$6, funding=$7, fees=COALESCE(fees,0)+$5,
			reconciliation_status=$8
		WHERE id=$1
	`, id, status, exitPx, realized, fees, reason, funding, recon)
}

func (s *Store) MarkPositionReconciling(ctx context.Context, id int64, provisionalExit, provisionalPnL float64, reason string) error {
	if s == nil || s.db == nil {
		return sql.ErrConnDone
	}
	return s.db.Exec(ctx, `
		UPDATE positions SET
			status='reconciling', remaining_qty=0, closed_at=NULL,
			reconciliation_status='reconciling',
			provisional_exit_price=$2, provisional_pnl=$3, exit_reason=$4
		WHERE id=$1
	`, id, provisionalExit, provisionalPnL, reason)
}

func (s *Store) LoadReconcilingPositions(ctx context.Context) ([]OpenPosition, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, symbol, side, quantity, remaining_qty, entry_price, leverage, stop_price, take_profit_price,
			status, has_stop, stop_order_id, tp_order_id, playbook, paper, risk_usd, fees, unprotected, opened_at,
			COALESCE(reconciliation_status,''), COALESCE(provisional_exit_price,0), COALESCE(provisional_pnl,0),
			COALESCE(exit_reason,'')
		FROM positions
		WHERE status = 'reconciling' OR reconciliation_status = 'reconciling'
		ORDER BY opened_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OpenPosition
	for rows.Next() {
		var p OpenPosition
		var rem sql.NullFloat64
		var stopID, tpID sql.NullInt64
		var playbook sql.NullString
		if err := rows.Scan(&p.ID, &p.Symbol, &p.Side, &p.Quantity, &rem, &p.EntryPrice, &p.Leverage, &p.StopPrice, &p.TakeProfitPrice,
			&p.Status, &p.HasStop, &stopID, &tpID, &playbook, &p.Paper, &p.RiskUSD, &p.Fees, &p.Unprotected, &p.OpenedAt,
			&p.ReconciliationStatus, &p.ProvisionalExitPrice, &p.ProvisionalPnL, &p.ExitReason); err != nil {
			return nil, err
		}
		if rem.Valid {
			p.RemainingQty = rem.Float64
		}
		if stopID.Valid {
			p.StopOrderID = stopID.Int64
		}
		if tpID.Valid {
			p.TPOrderID = tpID.Int64
		}
		if playbook.Valid {
			p.Playbook = playbook.String
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) InsertOrder(ctx context.Context, symbol, side, orderType, clientID string, exchangeID int64, price, qty float64, status string, reduceOnly bool) error {
	if s == nil || s.db == nil {
		return sql.ErrConnDone
	}
	return s.db.Exec(ctx, `
		INSERT INTO orders (symbol, side, order_type, client_order_id, exchange_order_id, price, quantity, status, reduce_only, intent_state)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
	`, symbol, side, orderType, clientID, exchangeID, price, qty, status, reduceOnly, status)
}

func (s *Store) UpdateOrderOutcome(ctx context.Context, clientID, status, intentState string, exchangeID int64, avgPx, filledQty, fees float64) error {
	if s == nil || s.db == nil {
		return sql.ErrConnDone
	}
	var updated string
	err := s.db.QueryRow(ctx, `
		UPDATE orders SET status=$2, intent_state=$3, exchange_order_id=$4, avg_price=$5, executed_qty=$6, fees=$7, updated_at=NOW()
		WHERE client_order_id=$1
		RETURNING client_order_id
	`, clientID, status, intentState, exchangeID, avgPx, filledQty, fees).Scan(&updated)
	if err == sql.ErrNoRows {
		return sql.ErrNoRows
	}
	return err
}

func (s *Store) LookupUnresolvedOrder(ctx context.Context, symbol string) (string, error) {
	if s == nil || s.db == nil {
		return "", sql.ErrConnDone
	}
	var clientID string
	err := s.db.QueryRow(ctx, `
		SELECT client_order_id FROM orders
		WHERE symbol=$1 AND intent_state IN ('PENDING', 'UNKNOWN')
		ORDER BY created_at DESC LIMIT 1
	`, symbol).Scan(&clientID)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return clientID, err
}

func (s *Store) LoadClosedTrades(ctx context.Context, mode string) ([]ClosedTrade, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT symbol, side, entry_time, exit_time, entry_price, exit_price, quantity, leverage,
			gross_pnl, fees, funding, net_pnl, r_multiple, exit_reason, COALESCE(entry_reason,''), COALESCE(session,''), mode
		FROM trades
		WHERE exit_time IS NOT NULL AND ($1 = '' OR mode = $1)
			AND COALESCE(reconciliation_status, 'verified') IN ('', 'verified', 'VERIFIED')
		ORDER BY exit_time ASC
	`, mode)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ClosedTrade
	for rows.Next() {
		var t ClosedTrade
		var exitPx sql.NullFloat64
		if err := rows.Scan(&t.Symbol, &t.Side, &t.EntryTime, &t.ExitTime, &t.EntryPrice, &exitPx, &t.Quantity, &t.Leverage,
			&t.GrossPnL, &t.Fees, &t.Funding, &t.NetPnL, &t.RMultiple, &t.ExitReason, &t.Playbook, &t.Session, &t.Mode); err != nil {
			return nil, err
		}
		if exitPx.Valid {
			t.ExitPrice = exitPx.Float64
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) InsertFill(ctx context.Context, symbol string, price, qty, commission float64) error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Exec(ctx, `
		INSERT INTO fills (symbol, price, quantity, commission)
		VALUES ($1,$2,$3,$4)
	`, symbol, price, qty, commission)
}

func (s *Store) InsertClosedTrade(ctx context.Context, t ClosedTrade) error {
	if s == nil || s.db == nil {
		return sql.ErrConnDone
	}
	if t.Mode == "" {
		t.Mode = "live"
	}
	status := t.ReconciliationStatus
	if status == "" {
		status = "verified"
	}
	if err := s.db.Exec(ctx, `
		INSERT INTO trades (
			mode, symbol, side, entry_time, exit_time, entry_price, exit_price, quantity, leverage,
			gross_pnl, fees, funding, net_pnl, r_multiple, exit_reason, entry_reason, session, reconciliation_status
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
	`, t.Mode, t.Symbol, t.Side, t.EntryTime, t.ExitTime, t.EntryPrice, t.ExitPrice, t.Quantity, t.Leverage,
		t.GrossPnL, t.Fees, t.Funding, t.NetPnL, t.RMultiple, t.ExitReason, t.Playbook, t.Session, status); err != nil {
		return err
	}
	if status != "verified" && status != "VERIFIED" {
		return nil
	}
	source := t.Mode + "_close"
	return s.db.Exec(ctx, `
		INSERT INTO pnl_ledger (gross_pnl, commission, funding, net_pnl, realized_pnl, source)
		VALUES ($1,$2,$3,$4,$5,$6)
	`, t.GrossPnL, t.Fees, t.Funding, t.NetPnL, t.NetPnL, source)
}
