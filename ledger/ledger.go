package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"encore.app/risk"
)

type Store struct {
	db          SQL
	Environment string
	AccountKey  string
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
	EntryOrderID         int64
	EntryClientOrderID   string
	CloseOrderID         int64
	CloseClientOrderID   string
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
	Environment          string
	AccountKey           string
	Cohort               string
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
	PositionID           int64
	EntryOrderID         int64
	CloseOrderID         int64
	Environment          string
	AccountKey           string
	Cohort               string
}

func (s *Store) InsertRiskEvent(ctx context.Context, severity, typ, symbol, message, action string) error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Exec(ctx, `
		INSERT INTO risk_events (severity, type, symbol, message, action_taken)
		VALUES ($1, $2, $3, $4, $5)
	`, severity, typ, symbol, redactSecrets(message), action)
}

func (s *Store) ResolveRiskEvents(ctx context.Context, typ, symbol string) error {
	if s == nil || s.db == nil {
		return nil
	}
	if typ == "" {
		return nil
	}
	if symbol == "" {
		return s.db.Exec(ctx, `
			UPDATE risk_events SET resolved = true
			WHERE resolved = false AND type = $1
		`, typ)
	}
	return s.db.Exec(ctx, `
		UPDATE risk_events SET resolved = true
		WHERE resolved = false AND type = $1 AND COALESCE(symbol,'') = $2
	`, typ, symbol)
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

func (s *Store) EnsureAccountIdentity(ctx context.Context, environment, accountKey, restBase string) error {
	if s == nil || s.db == nil || environment == "" {
		return nil
	}
	var existingEnv, existingKey string
	err := s.db.QueryRow(ctx, `SELECT environment, account_key FROM account_identity WHERE id='current'`).Scan(&existingEnv, &existingKey)
	if err == nil {
		if existingEnv != environment || (accountKey != "" && existingKey != "" && existingKey != accountKey) {
			return fmt.Errorf("stored account identity %s/%s does not match %s/%s", existingEnv, existingKey, environment, accountKey)
		}
		return nil
	}
	if !isNoRows(err) {
		return err
	}
	return s.db.Exec(ctx, `
		INSERT INTO account_identity (id, environment, account_key, rest_base)
		VALUES ('current', $1, $2, $3)
		ON CONFLICT (id) DO NOTHING
	`, environment, accountKey, restBase)
}

func (s *Store) WindowedLedger(ctx context.Context, environment, accountKey string, since time.Time) (realized, fees, funding, net float64, unscoped int, err error) {
	if s == nil || s.db == nil {
		return 0, 0, 0, 0, 0, nil
	}
	err = s.db.QueryRow(ctx, `
		SELECT COALESCE(SUM(gross_pnl),0), COALESCE(SUM(fees),0), COALESCE(SUM(funding),0), COALESCE(SUM(net_pnl),0)
		FROM trades
		WHERE exit_time IS NOT NULL AND exit_time >= $1
			AND environment = $2 AND account_key = $3
			AND COALESCE(reconciliation_status, 'verified') IN ('', 'verified', 'VERIFIED')
	`, since, environment, accountKey).Scan(&realized, &fees, &funding, &net)
	if err != nil {
		return
	}
	_ = s.db.QueryRow(ctx, `
		SELECT COUNT(*) FROM trades
		WHERE exit_time IS NOT NULL AND exit_time >= $1
			AND (COALESCE(environment,'') = '' OR COALESCE(account_key,'') = '')
			AND COALESCE(cohort,'') <> 'legacy_test'
	`, since).Scan(&unscoped)
	return
}

// ListBoundClosedTrades returns closed trades already stamped to this exchange account.
func (s *Store) ListBoundClosedTrades(ctx context.Context, environment, accountKey string, since time.Time) ([]ClosedTrade, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT symbol, side, quantity, COALESCE(gross_pnl,0), COALESCE(fees,0), COALESCE(funding,0), COALESCE(net_pnl,0),
			COALESCE(entry_order_id,0), COALESCE(close_order_id,0)
		FROM trades
		WHERE exit_time IS NOT NULL AND exit_time >= $1
			AND environment = $2 AND account_key = $3
			AND COALESCE(reconciliation_status, 'verified') IN ('', 'verified', 'VERIFIED')
		ORDER BY exit_time ASC
	`, since, environment, accountKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ClosedTrade
	for rows.Next() {
		var t ClosedTrade
		if err := rows.Scan(&t.Symbol, &t.Side, &t.Quantity, &t.GrossPnL, &t.Fees, &t.Funding, &t.NetPnL, &t.EntryOrderID, &t.CloseOrderID); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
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
				playbook=$12, paper=$13, risk_usd=$14, fees=$15, unprotected=$16,
				entry_order_id=$17, entry_client_order_id=$18, close_order_id=$19, close_client_order_id=$20,
			environment=CASE WHEN COALESCE(environment,'')='' THEN $21 ELSE environment END,
			account_key=CASE WHEN COALESCE(account_key,'')='' THEN $22 ELSE account_key END,
			cohort=CASE WHEN COALESCE(cohort,'')='' THEN $23 ELSE cohort END
			WHERE id=$1
		`, p.ID, p.Quantity, p.RemainingQty, p.EntryPrice, p.Leverage, p.StopPrice,
			p.TakeProfitPrice, status, p.HasStop, p.StopOrderID, p.TPOrderID,
			p.Playbook, p.Paper, p.RiskUSD, p.Fees, p.Unprotected,
			p.EntryOrderID, p.EntryClientOrderID, p.CloseOrderID, p.CloseClientOrderID,
			p.Environment, p.AccountKey, p.Cohort)
		return p.ID, err
	}
	var id int64
	err := s.db.QueryRow(ctx, `
		INSERT INTO positions (
			symbol, side, quantity, remaining_qty, entry_price, leverage, stop_price, take_profit_price,
			status, has_stop, stop_order_id, tp_order_id, playbook, paper, risk_usd, fees, unprotected,
			entry_order_id, entry_client_order_id, close_order_id, close_client_order_id,
			environment, account_key, cohort
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24)
		RETURNING id
	`, p.Symbol, p.Side, p.Quantity, p.RemainingQty, p.EntryPrice, p.Leverage, p.StopPrice, p.TakeProfitPrice,
		status, p.HasStop, p.StopOrderID, p.TPOrderID, p.Playbook, p.Paper, p.RiskUSD, p.Fees, p.Unprotected,
		p.EntryOrderID, p.EntryClientOrderID, p.CloseOrderID, p.CloseClientOrderID,
		p.Environment, p.AccountKey, p.Cohort).Scan(&id)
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
	var stopID, tpID, entryOID, closeOID sql.NullInt64
	var playbook, entryCID, closeCID sql.NullString
	query := `
		SELECT id, symbol, side, quantity, remaining_qty, entry_price, leverage, stop_price, take_profit_price,
			status, has_stop, stop_order_id, tp_order_id, playbook, paper, risk_usd, fees, unprotected, opened_at,
			entry_order_id, entry_client_order_id, close_order_id, close_client_order_id
		FROM positions
		WHERE status IN ('open', 'stop_placing', 'unprotected', 'flattening', 'reconciling')`
	args := []any{}
	if paper != nil {
		query += ` AND paper = $1`
		args = append(args, *paper)
	}
	query += ` ORDER BY opened_at DESC LIMIT 1`
	err := s.db.QueryRow(ctx, query, args...).Scan(&p.ID, &p.Symbol, &p.Side, &p.Quantity, &rem, &p.EntryPrice, &p.Leverage, &p.StopPrice, &p.TakeProfitPrice,
		&p.Status, &p.HasStop, &stopID, &tpID, &playbook, &p.Paper, &p.RiskUSD, &p.Fees, &p.Unprotected, &p.OpenedAt,
		&entryOID, &entryCID, &closeOID, &closeCID)
	if isNoRows(err) {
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
	if entryOID.Valid {
		p.EntryOrderID = entryOID.Int64
	}
	if closeOID.Valid {
		p.CloseOrderID = closeOID.Int64
	}
	if entryCID.Valid {
		p.EntryClientOrderID = entryCID.String
	}
	if closeCID.Valid {
		p.CloseClientOrderID = closeCID.String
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
			COALESCE(exit_reason,''), entry_order_id, entry_client_order_id, close_order_id, close_client_order_id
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
		var stopID, tpID, entryOID, closeOID sql.NullInt64
		var playbook, entryCID, closeCID sql.NullString
		if err := rows.Scan(&p.ID, &p.Symbol, &p.Side, &p.Quantity, &rem, &p.EntryPrice, &p.Leverage, &p.StopPrice, &p.TakeProfitPrice,
			&p.Status, &p.HasStop, &stopID, &tpID, &playbook, &p.Paper, &p.RiskUSD, &p.Fees, &p.Unprotected, &p.OpenedAt,
			&p.ReconciliationStatus, &p.ProvisionalExitPrice, &p.ProvisionalPnL, &p.ExitReason,
			&entryOID, &entryCID, &closeOID, &closeCID); err != nil {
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
		if entryOID.Valid {
			p.EntryOrderID = entryOID.Int64
		}
		if closeOID.Valid {
			p.CloseOrderID = closeOID.Int64
		}
		if entryCID.Valid {
			p.EntryClientOrderID = entryCID.String
		}
		if closeCID.Valid {
			p.CloseClientOrderID = closeCID.String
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
		INSERT INTO orders (symbol, side, order_type, client_order_id, exchange_order_id, price, quantity, status, reduce_only, intent_state, environment, account_key)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
	`, symbol, side, orderType, clientID, exchangeID, price, qty, status, reduceOnly, status, s.Environment, s.AccountKey)
}

func (s *Store) UpdateOrderOutcome(ctx context.Context, clientID, status, intentState string, exchangeID int64, avgPx, filledQty, fees float64) error {
	if s == nil || s.db == nil {
		return sql.ErrConnDone
	}
	var updated string
	// updated_at on an UNKNOWN row marks when it became UNKNOWN; repeated
	// UNKNOWN writes from retries must not slide the -2013 grace window.
	err := s.db.QueryRow(ctx, `
		UPDATE orders SET status=$2, intent_state=$3, exchange_order_id=$4, avg_price=$5, executed_qty=$6, fees=$7,
			updated_at = CASE WHEN intent_state = 'UNKNOWN' AND $3 = 'UNKNOWN' THEN updated_at ELSE NOW() END
		WHERE client_order_id=$1
		RETURNING client_order_id
	`, clientID, status, intentState, exchangeID, avgPx, filledQty, fees).Scan(&updated)
	if isNoRows(err) {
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
		WHERE symbol=$1 AND reduce_only=false AND intent_state IN ('PENDING', 'UNKNOWN')
		ORDER BY created_at DESC LIMIT 1
	`, symbol).Scan(&clientID)
	if isNoRows(err) {
		return "", nil
	}
	return clientID, err
}

func (s *Store) LookupUnresolvedClose(ctx context.Context, symbol string) (string, error) {
	if s == nil || s.db == nil {
		return "", sql.ErrConnDone
	}
	var clientID string
	err := s.db.QueryRow(ctx, `
		SELECT client_order_id FROM orders
		WHERE symbol=$1 AND reduce_only=true AND intent_state IN ('PENDING', 'UNKNOWN')
		ORDER BY created_at DESC LIMIT 1
	`, symbol).Scan(&clientID)
	if isNoRows(err) {
		return "", nil
	}
	return clientID, err
}

func (s *Store) LookupIntent(ctx context.Context, clientID string) (createdAtUnixMs int64, qty float64, reduceOnly bool, err error) {
	if s == nil || s.db == nil {
		return 0, 0, false, sql.ErrConnDone
	}
	var created time.Time
	err = s.db.QueryRow(ctx, `
		SELECT created_at, quantity, reduce_only FROM orders WHERE client_order_id=$1
		ORDER BY id DESC LIMIT 1
	`, clientID).Scan(&created, &qty, &reduceOnly)
	if err != nil {
		return 0, 0, false, err
	}
	return created.UnixMilli(), qty, reduceOnly, nil
}

// LookupIntentUpdatedAt returns the journal row's updated_at, which for an
// UNKNOWN intent is the moment it transitioned to UNKNOWN.
func (s *Store) LookupIntentUpdatedAt(ctx context.Context, clientID string) (int64, error) {
	if s == nil || s.db == nil {
		return 0, sql.ErrConnDone
	}
	var updated time.Time
	err := s.db.QueryRow(ctx, `
		SELECT updated_at FROM orders WHERE client_order_id=$1
		ORDER BY id DESC LIMIT 1
	`, clientID).Scan(&updated)
	if err != nil {
		return 0, err
	}
	return updated.UnixMilli(), nil
}

type UnresolvedOrder struct {
	Symbol        string
	ClientOrderID string
	IntentState   string
	ReduceOnly    bool
}

func (s *Store) ListUnresolvedOrders(ctx context.Context) ([]UnresolvedOrder, error) {
	if s == nil || s.db == nil {
		return nil, sql.ErrConnDone
	}
	rows, err := s.db.Query(ctx, `
		SELECT symbol, client_order_id, intent_state, reduce_only
		FROM orders
		WHERE intent_state IN ('PENDING', 'UNKNOWN')
		ORDER BY created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UnresolvedOrder
	for rows.Next() {
		var o UnresolvedOrder
		if err := rows.Scan(&o.Symbol, &o.ClientOrderID, &o.IntentState, &o.ReduceOnly); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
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
		INSERT INTO fills (symbol, price, quantity, commission, environment, account_key)
		VALUES ($1,$2,$3,$4,$5,$6)
	`, symbol, price, qty, commission, s.Environment, s.AccountKey)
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
			gross_pnl, fees, funding, net_pnl, r_multiple, exit_reason, entry_reason, session, reconciliation_status,
			position_id, entry_order_id, close_order_id, environment, account_key, cohort
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24)
	`, t.Mode, t.Symbol, t.Side, t.EntryTime, t.ExitTime, t.EntryPrice, t.ExitPrice, t.Quantity, t.Leverage,
		t.GrossPnL, t.Fees, t.Funding, t.NetPnL, t.RMultiple, t.ExitReason, t.Playbook, t.Session, status,
		nullIfZero(t.PositionID), nullIfZero(t.EntryOrderID), nullIfZero(t.CloseOrderID),
		t.Environment, t.AccountKey, t.Cohort); err != nil {
		return err
	}
	if status != "verified" && status != "VERIFIED" {
		return nil
	}
	source := t.Mode + "_close"
	return s.db.Exec(ctx, `
		INSERT INTO pnl_ledger (gross_pnl, commission, funding, net_pnl, realized_pnl, source, environment, account_key)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
	`, t.GrossPnL, t.Fees, t.Funding, t.NetPnL, t.NetPnL, source, t.Environment, t.AccountKey)
}

func nullIfZero(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}

// PersistVerifiedClose atomically inserts the verified trade, credits pnl_ledger,
// and closes the position. credited is false when this position was already closed
// and verified, so callers must not RecordClosePnL again.
func (s *Store) PersistVerifiedClose(ctx context.Context, positionID int64, t ClosedTrade, exitPx, realized, fees, funding float64, reason string) (credited bool, err error) {
	if s == nil || s.db == nil {
		return false, sql.ErrConnDone
	}
	beginner, ok := s.db.(Beginner)
	if !ok {
		return false, sql.ErrTxDone
	}
	tx, err := beginner.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	if t.Mode == "" {
		t.Mode = "live"
	}
	if t.ReconciliationStatus == "" {
		t.ReconciliationStatus = "verified"
	}
	t.PositionID = positionID

	var status, recon string
	if positionID > 0 {
		scanErr := tx.QueryRow(ctx, `
			SELECT status, COALESCE(reconciliation_status,'') FROM positions WHERE id=$1 FOR UPDATE
		`, positionID).Scan(&status, &recon)
		if isNoRows(scanErr) {
			err = scanErr
			return false, err
		}
		if scanErr != nil {
			err = scanErr
			return false, err
		}
		if status == "closed" && (recon == "verified" || recon == "VERIFIED" || recon == "") {
			if cerr := tx.Commit(); cerr != nil {
				err = cerr
				return false, err
			}
			return false, nil
		}
	}

	var insertedID int64
	insertErr := tx.QueryRow(ctx, `
		INSERT INTO trades (
			mode, symbol, side, entry_time, exit_time, entry_price, exit_price, quantity, leverage,
			gross_pnl, fees, funding, net_pnl, r_multiple, exit_reason, entry_reason, session, reconciliation_status,
			position_id, entry_order_id, close_order_id, environment, account_key, cohort
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24)
		ON CONFLICT (position_id) WHERE position_id IS NOT NULL DO NOTHING
		RETURNING id
	`, t.Mode, t.Symbol, t.Side, t.EntryTime, t.ExitTime, t.EntryPrice, t.ExitPrice, t.Quantity, t.Leverage,
		t.GrossPnL, t.Fees, t.Funding, t.NetPnL, t.RMultiple, t.ExitReason, t.Playbook, t.Session, t.ReconciliationStatus,
		nullIfZero(t.PositionID), nullIfZero(t.EntryOrderID), nullIfZero(t.CloseOrderID),
		t.Environment, t.AccountKey, t.Cohort).Scan(&insertedID)
	already := isNoRows(insertErr)
	if insertErr != nil && !already {
		err = insertErr
		return false, err
	}

	if positionID > 0 {
		if err = tx.Exec(ctx, `
			UPDATE positions SET
				status='closed', closed_at=NOW(), remaining_qty=0,
				exit_price=$2, realized_pnl=$3, exit_fees=$4, exit_reason=$5, funding=$6,
				fees=COALESCE(fees,0)+$4, reconciliation_status='verified',
				close_order_id=COALESCE($7, close_order_id)
			WHERE id=$1 AND status IN ('open','unprotected','flattening','reconciling')
		`, positionID, exitPx, realized, fees, reason, funding, nullIfZero(t.CloseOrderID)); err != nil {
			return false, err
		}
	}

	if already {
		if cerr := tx.Commit(); cerr != nil {
			err = cerr
			return false, err
		}
		return false, nil
	}

	source := t.Mode + "_close"
	if err = tx.Exec(ctx, `
		INSERT INTO pnl_ledger (gross_pnl, commission, funding, net_pnl, realized_pnl, source, trade_id, environment, account_key)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
	`, t.GrossPnL, t.Fees, t.Funding, t.NetPnL, t.NetPnL, source, insertedID, t.Environment, t.AccountKey); err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// isNoRows reports an empty QueryRow result. database/sql returns sql.ErrNoRows,
// but Encore's sqldb wraps it as a not_found error ("not_found: sql: no rows in
// result set"), so a plain == comparison misses it on Encore Cloud.

func (s *Store) ListUnscopedClosedTrades(ctx context.Context, since time.Time) ([]UnscopedClosedTrade, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, symbol, side, quantity, entry_price, COALESCE(exit_price,0), entry_time, exit_time,
			COALESCE(entry_order_id,0), COALESCE(close_order_id,0)
		FROM trades
		WHERE exit_time IS NOT NULL AND exit_time >= $1
			AND (COALESCE(environment,'') = '' OR COALESCE(account_key,'') = '')
			AND COALESCE(reconciliation_status, 'verified') IN ('', 'verified', 'VERIFIED')
		ORDER BY exit_time ASC
	`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UnscopedClosedTrade
	for rows.Next() {
		var t UnscopedClosedTrade
		if err := rows.Scan(&t.ID, &t.Symbol, &t.Side, &t.Quantity, &t.EntryPrice, &t.ExitPrice, &t.EntryTime, &t.ExitTime, &t.EntryOrderID, &t.CloseOrderID); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// AttributeClosedTrade stamps provenance only when the row is still unscoped.
func (s *Store) AttributeClosedTrade(ctx context.Context, id int64, environment, accountKey string) error {
	if s == nil || s.db == nil || id <= 0 || environment == "" || accountKey == "" {
		return nil
	}
	if err := s.db.Exec(ctx, `
		UPDATE trades
		SET environment = $2, account_key = $3
		WHERE id = $1 AND (COALESCE(environment,'') = '' OR COALESCE(account_key,'') = '')
	`, id, environment, accountKey); err != nil {
		return err
	}
	return s.db.Exec(ctx, `
		UPDATE pnl_ledger
		SET environment = $2, account_key = $3
		WHERE trade_id = $1 AND (COALESCE(environment,'') = '' OR COALESCE(account_key,'') = '')
	`, id, environment, accountKey)
}

// SetClosedTradeCohortIfEmpty tags a proven trade with its strategy cohort.
func (s *Store) SetClosedTradeCohortIfEmpty(ctx context.Context, id int64, cohort string) error {
	if s == nil || s.db == nil || id <= 0 || cohort == "" {
		return nil
	}
	return s.db.Exec(ctx, `
		UPDATE trades SET cohort = $2
		WHERE id = $1 AND COALESCE(cohort,'') = ''
	`, id, cohort)
}

// MarkUnmatchedUnscopedLegacy separates earlier unscoped test trades from the
// current Demo book. It does not stamp them as Demo or live.
func (s *Store) MarkUnmatchedUnscopedLegacy(ctx context.Context, before time.Time) error {
	if s == nil || s.db == nil || before.IsZero() {
		return nil
	}
	return s.db.Exec(ctx, `
		UPDATE trades
		SET cohort = 'legacy_test'
		WHERE exit_time IS NOT NULL AND exit_time < $1
			AND (COALESCE(environment,'') = '' OR COALESCE(account_key,'') = '')
			AND COALESCE(cohort,'') = ''
	`, before)
}

func (s *Store) ListClosedTradesForEnvironment(ctx context.Context, mode, environment string) ([]ClosedTrade, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT symbol, side, entry_time, exit_time, entry_price, exit_price, quantity, leverage,
			gross_pnl, fees, funding, net_pnl, r_multiple, exit_reason, COALESCE(entry_reason,''), COALESCE(session,''), mode,
			COALESCE(environment,''), COALESCE(account_key,'')
		FROM trades
		WHERE exit_time IS NOT NULL AND ($1 = '' OR mode = $1)
			AND COALESCE(reconciliation_status, 'verified') IN ('', 'verified', 'VERIFIED')
			AND ($2 = '' OR COALESCE(environment,'') = $2)
		ORDER BY exit_time ASC
	`, mode, environment)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ClosedTrade
	for rows.Next() {
		var t ClosedTrade
		var exitPx sql.NullFloat64
		if err := rows.Scan(&t.Symbol, &t.Side, &t.EntryTime, &t.ExitTime, &t.EntryPrice, &exitPx, &t.Quantity, &t.Leverage,
			&t.GrossPnL, &t.Fees, &t.Funding, &t.NetPnL, &t.RMultiple, &t.ExitReason, &t.Playbook, &t.Session, &t.Mode,
			&t.Environment, &t.AccountKey); err != nil {
			return nil, err
		}
		if exitPx.Valid {
			t.ExitPrice = exitPx.Float64
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func isNoRows(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, sql.ErrNoRows) || strings.Contains(err.Error(), "no rows in result set")
}

func redactSecrets(s string) string {
	if s == "" {
		return s
	}
	lower := strings.ToLower(s)
	out := s
	searchFrom := 0
	for {
		i := strings.Index(lower[searchFrom:], "signature=")
		if i < 0 {
			return out
		}
		i += searchFrom
		j := i + len("signature=")
		k := j
		for k < len(out) {
			c := out[k]
			if c == '&' || c == '"' || c == ' ' || c == '\n' {
				break
			}
			k++
		}
		out = out[:j] + "REDACTED" + out[k:]
		lower = strings.ToLower(out)
		searchFrom = j + len("REDACTED")
	}
}
