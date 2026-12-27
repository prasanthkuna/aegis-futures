export const MISSING = "Not available";

export function eli(term: string, explanation: string) {
  return `${term} (${explanation})`;
}

export function money(n?: number | null, digits = 2) {
  return typeof n === "number" && Number.isFinite(n)
    ? new Intl.NumberFormat("en-US", { style: "currency", currency: "USD", minimumFractionDigits: digits, maximumFractionDigits: digits }).format(n)
    : MISSING;
}
export function number(n?: number | null, digits = 0) {
  return typeof n === "number" && Number.isFinite(n) ? n.toLocaleString("en-US", { maximumFractionDigits: digits }) : MISSING;
}
export function percent(n?: number | null, digits = 1) {
  return typeof n === "number" && Number.isFinite(n) ? `${n.toFixed(digits)}%` : MISSING;
}
export function positivePrice(n?: number | null) {
  return typeof n === "number" && Number.isFinite(n) && n > 0 ? number(n, 4) : MISSING;
}
export function coin(symbol?: string) { return symbol?.replace(/USDT$/, "") || MISSING; }
export function timeLabel(s?: string) {
  if (!s || !Number.isFinite(Date.parse(s))) return MISSING;
  return new Date(s).toLocaleString(undefined, { hour: "2-digit", minute: "2-digit", month: "short", day: "numeric", timeZone: "Asia/Kolkata", timeZoneName: "short" });
}
export function holdLabel(seconds?: number) {
  if (typeof seconds !== "number" || !Number.isFinite(seconds) || seconds < 0) return MISSING;
  const h = Math.floor(seconds / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  return `${h}h ${m}m`;
}

const strategies: Record<string, [string, string]> = {
  POLAR_SHORT: ["Polar Short", "Takes only SHORT setups posted by PolarBerAI for the top 20 coins."],
  S4_SQUEEZE_LIBERAL: ["S4 Squeeze Breakout", "Looks for price to leave a tight recent range after volatility has narrowed."],
  S4_SQUEEZE_BREAK: ["S4 Squeeze Breakout", "Looks for price to leave a tight recent range after volatility has narrowed."],
  S11_EMA_TREND_STRICT: ["S11 EMA Trend Pullback", "Looks for a pullback toward the fast moving average while the slower trend is intact."],
  S11_EMA_TREND_LIBERAL: ["S11 EMA Trend Pullback", "Looks for a pullback toward the fast moving average while the slower trend is intact."],
  MOMENTUM_BURST: ["Momentum Burst", "Looks for strong trading activity and a break of recent prices."],
  SESSION_BREAKOUT: ["Session Breakout", "Looks for price to move outside its recent trading range."],
  FORCED_FLOW_FADE: ["Forced Flow Fade", "Looks for a sharp move and falling open interest."],
  MEAN_REVERT_VWAP: ["VWAP Mean Revert", "Looks for an unusually large move away from a traded-volume average."],
  VOL_CLIMAX_FADE: ["Volume Climax Fade", "Looks for unusually high volume and a price move that may be exhausted."],
  BB_STRETCH_REVERT: ["Bollinger Stretch Revert", "Looks for a price move outside its usual volatility range."],
};
export function strategy(id?: string) {
  return (id && strategies[id]) || ["Strategy", "The engine has not supplied a plain-language rule for this strategy."];
}
export function strategyDisplay(id?: string) {
  const [name, explanation] = strategy(id);
  return eli(name, explanation);
}

const tournamentStrategies: Record<string, [string, string]> = {
  c1_btc_s4_squeeze: ["S4 Squeeze Breakout", "Looks for price to leave a tight recent range after volatility has narrowed."],
  c2_btc_squeeze_flow: ["S4 Squeeze with Flow", "Looks for a squeeze breakout only when trading flow agrees with the move."],
  c3_donchian_4h: ["Donchian 4h Breakout", "Looks for price to break the recent 4-hour high or low."],
  c4_ema200_rsi: ["EMA200 RSI Pullback", "Looks for a pullback toward the long-term average while momentum cools."],
  c5_no_trade: ["No Trade", "Stays flat when none of the tested strategies earned the right to trade."],
};
export function tournamentStrategyDisplay(id?: string, fallback?: string) {
  const base = (id || "").split("+")[0];
  if (base && tournamentStrategies[base]) {
    const [name, explanation] = tournamentStrategies[base];
    return eli(name, explanation);
  }
  if (id && strategies[id]) return strategyDisplay(id);
  if (fallback) return fallback;
  return id || "Strategy";
}

export function ruleCheckLabel(name?: string, detail?: string) {
  const labels: Record<string, string> = {
    atr_squeeze: "ATR Squeeze",
    range_break: "Range Break",
    ema21_side: "EMA21 Side",
    ema_trend: "EMA Trend",
    pullback_band: "Pullback Band",
    rsi_band: "RSI Band",
  };
  if (name && labels[name]) return labels[name];
  if (detail) return detail;
  return "Rule check";
}

export function cohortLabel(cohort?: string) {
  if (cohort === "core_validated") return "Historically tested core";
  if (cohort === "demo_soak") return "Top-20 Soak";
  return "Cohort";
}

const reasons: Record<string, string> = {
  in_position: "A trade is already open.",
  already_in_position: "A trade is already open.",
  kill_switch: "Trading is stopped by the kill switch.",
  paused: "New trades are paused.",
  not_armed: "Waiting to start.",
  trading_disabled: "Trading is switched off.",
  risk_limit: "A safety limit is blocking new trades.",
  daily_hard_stop: "Today's loss limit was reached.",
  weekly_hard_stop: "This week's loss limit was reached.",
  max_trades_day: "Today's trade limit was reached.",
  max_trades_per_day: "Today's trade limit was reached.",
  max_positions: "The maximum number of open trades was reached.",
  cooldown: "Waiting after a recent loss.",
  consecutive_losses: "Paused after consecutive losses.",
  gates_blocked: "One or more safety or strategy checks have not passed.",
  await_setup: "The strategy's rules are not met yet.",
  await_polar_short: "Waiting for a PolarBerAI SHORT post.",
  long_signal: "Skipped because this post is a LONG setup.",
  coin_not_in_top20: "Skipped because this coin is outside the top 20.",
  invalid_post: "Skipped because the post is not a valid setup.",
  ambiguous_post: "Skipped because the post is ambiguous.",
  wrong_author: "Skipped because the author is not PolarBerAI.",
  not_original_post: "Skipped because this is not an original post.",
  stale_signal: "Skipped because the post is older than four hours.",
  duplicate_post: "Skipped because this post was already recorded.",
  duplicate_signal_ref: "Skipped because this signal reference was already recorded.",
  invalid_price_order: "Skipped because stop, entry, and target prices are not in SHORT order.",
  missing_fields: "Skipped because the post is missing required fields.",
  feed_waiting: "Waiting for the first PolarBerAI post.",
  feed_stale: "The Polar feed has gone quiet.",
  x_feed_unhealthy: "X polling is failing.",
  drawdown_circuit_breaker: "New entries are blocked after a 35% drop from peak equity.",
  polar_time_stop: "Maximum holding time reached",
  polar_stop: "Stop-loss reached",
  polar_tp: "Profit target reached",
  entry_expired: "Unfilled entry canceled after four hours",
  setup_invalidated: "Unfilled entry canceled because the setup was invalidated",
  wide_spread: "Spread is too wide to enter safely.",
  waiting_squeeze: "Waiting for ATR to coil inside the 20-bar squeeze band.",
  waiting_range_break: "Squeeze is on; waiting for a 10-bar high/low break.",
  waiting_ema21: "Range broke; waiting for close vs EMA21 confirmation.",
  waiting_ema_trend: "Waiting for EMA12 and EMA48 to agree on trend.",
  waiting_pullback: "Trend is on; waiting for price to pull back into the EMA12 band.",
  waiting_rsi: "Pullback is on; waiting for RSI to sit in the entry band.",
  no_1h: "Waiting for enough complete hourly price candles.",
  market_data_unhealthy: "Market data is not reliable right now.",
  startup_reconcile_pending: "Checking saved orders and positions after restart.",
  state_mismatch: "Saved records and the exchange need to be checked.",
  reconciling_close: "A close is being reconciled against exchange fills. New trades stay paused until it is verified.",
  reconciling: "A close is being reconciled against exchange fills. New trades stay paused until it is verified.",
  verified: "Close verified against exchange fills.",
  startup_reconcile_failed: "Checking saved orders and positions after restart failed. New trades are paused.",
  stop_failed: "The protective stop could not be placed, so the trade was closed.",
  tp_failed: "The profit target order could not be placed. The stop-loss stays active.",
  stop_missing: "The protective stop is missing.",
  guardian: "Guardian safety check failed.",
  guardian_emergency_close: "Guardian emergency-closed the trade for safety.",
  unknown: "Order status unknown. Do not place another order until the original order is confirmed.",
  core_stop: "Stop-loss reached",
  core_tp_rr: "Profit target reached",
  core_time_stop: "Maximum holding time reached",
  "full_tp_2.5r": "Profit target reached",
  manual_kill: "Stopped by the operator",
  momentum_fade: "Momentum weakened",
  exchange_flat: "Exchange reports no open position",
  stale_72h: "Trade held too long",
  unprotected_flatten: "Closed because the protective stop was missing",
};
export function alertTitle(e: { title?: string; type?: string; message?: string; actionTaken?: string }) {
  if (e.title) return e.title;
  const action = e.actionTaken || "";
  const message = e.message || "";
  if (e.type === "guardian" && action === "emergency_close") return "Guardian emergency close";
  if (e.type === "guardian" && action === "reconcile_close") return "Guardian reconciled a flat exchange position";
  if (e.type === "guardian" && /missing_exchange_stop/i.test(message)) return "Guardian found a missing exchange stop";
  if (e.type === "guardian" && action === "pause") return "Guardian read paused";
  if (e.type === "guardian") return "Guardian safety check failed";
  if (e.type === "stop_failed") return "Protective stop could not be placed";
  if (e.type === "tp_failed") return "Profit-target order could not be placed";
  if (e.type === "state_mismatch") return "Saved position and exchange position disagree";
  return reason(e.type) !== "No reason reported by the engine." ? reason(e.type) : (message || MISSING);
}

export function reason(code?: string) {
  if (!code) return "No reason reported by the engine.";
  if (/UNKNOWN|unknown execution/i.test(code)) return reasons.unknown;
  const floor = code.match(/^below_floor_(\d+)$/);
  if (floor) return `Needs ${floor[1]} more rule-score points.`;
  return reasons[code.toLowerCase()] || code;
}
const states: Record<string, string> = {
  SCANNING: "Watching markets", SETUP_FOUND: "Checking a possible setup",
  RISK_CHECKING: "Checking safety limits", ORDER_PLACING: "Preparing an order",
  ENTRY_PENDING: "Waiting for order confirmation", ENTRY_FILLED: "Order filled",
  STOP_PLACING: "Checking trade protection", IN_POSITION: "Trade open",
  EXIT_PENDING: "Closing the trade", CLOSED: "Trade closed", COOLDOWN: "Waiting after a recent trade",
  IDLE: "Idle", ERROR: "Engine reported an error",
  PAUSED: "New trades paused", KILL_SWITCH: "Stopped", UNKNOWN: "Order status unknown",
  RECONCILING: "Reconciling a close with the exchange", VERIFIED: "Close verified",
};
export function engineState(raw?: string) {
  if (!raw) return MISSING;
  const plain = states[raw.toUpperCase()] || "Checking engine status";
  return plain;
}
export function direction(side?: string) {
  return side === "LONG" ? "Long · price up" : side === "SHORT" ? "Short · price down" : "No direction confirmed";
}
export function sessionName(raw?: string) {
  const labels: Record<string, string> = {
    asia: "Asia Session Band",
    london: "London Session Band",
    us: "US Session Band",
    late_us: "Late US Session Band",
    CORE_1H: "Hourly Checks",
    POLAR_1H: "Polar feed",
  };
  return labels[raw ?? ""] || MISSING;
}

export const L = {
  exchangeWallet: "Wallet balance",
  allocated: "Strategy budget",
  available: "Free to use",
  unrealized: "Open profit/loss",
  realized: "Realized P/L",
  net: "Closed net profit/loss",
  today: "Today (UTC)",
  week: "This week (UTC)",
  fees: "Fees",
  funding: "Funding",
  transfers: "Deposits and Transfers",
  drawdown: "Max Drawdown",
  reconRealized: "Realized P/L Delta",
  reconFees: "Fees Delta",
  reconFunding: "Funding Delta",
  reconNet: "Net P/L Delta",
  entry: "Entry Price",
  mark: "Mark Price",
  stop: "Stop-Loss Price",
  target: "Take-Profit Price",
  liq: "Liquidation Price",
  r: "R-Multiple",
  peakR: "Peak R",
  hold: "Hold Time",
  holdCap: "Holding limit",
  adl: "ADL Quantile",
  atr: "ATR",
  spread: "Spread",
  volume: "24h Quote Volume",
  readiness: "Readiness",
  slippage: "Slippage",
  playbook: "Playbook",
  clientId: "Client Order ID",
  stopId: "Stop Order ID",
  tpId: "Target Order ID",
  leverage: "Leverage",
  qty: "Quantity",
  tradesToday: "Trades Today",
  dailyCap: "Daily Trade Cap",
  dailyLoss: "Daily Loss Limit",
  weeklyLoss: "Weekly Loss Limit",
  risk: "Risk Per Trade",
  maxOpen: "Max Open Positions",
  dsr: "Deflated Sharpe",
  ci: "95% Bootstrap CI",
  p1k: "P($1k before $250)",
  pHalf: "P(−50%)",
  growth: "30-day Survival-Adjusted Growth",
  median30: "Median 30-day Balance",
  p05: "5th Percentile 30-day Balance",
  worst30: "Worst 30-day Balance",
  trades: "Trades",
  netTrade: "Net / Trade",
  holdout: "Holdout Status",
  decision: "Decision",
  coreRollup: "Historically tested core",
  soakRollup: "Top-20 Demo Soak",
  overview: "Home",
  radarTab: "Signals",
  scorecardTab: "Backtest",
  positionTab: "Position",
  historyTab: "History",
  safetyTab: "Safety",
  settingsTab: "Settings",
  coin: "Coin",
  cohort: "Cohort",
  ruleChecks: "Live Rule Checks",
  blockWait: "Block / Wait Reason",
  nextBar: "Next 1h Bar Check",
  candidate: "Candidate",
  knockout: "Knockout R1–R5",
  direction: "Direction",
  gross: "Gross P/L",
  closedWhen: "When / Why Closed",
  filterCoin: "Filter Coin",
  sortBy: "Sort By",
  exitTime: "Exit Time",
  winRate: "Win Rate",
  profitFactor: "Profit Factor",
  accountMode: "Account Mode",
  dataHealth: "Market Data Health",
  healthy: "Healthy",
  stale: "Stale",
  unhealthy: "Unhealthy",
  unknownHealth: "Unavailable",
  fixedTpTrades: "Fixed TP Trades",
  fixedTpReturn: "Fixed TP Mean Return",
  trendTrades: "Trend Trades",
  trendReturn: "Trend Mean Return",
  chosenExit: "Chosen Exit",
  severity: "Severity",
  resolved: "Resolved",
  engineLog: "Engine Log",
};
