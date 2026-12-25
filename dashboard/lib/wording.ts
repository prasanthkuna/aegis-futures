export const MISSING = "Not available";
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
  return new Date(s).toLocaleString(undefined, { hour: "2-digit", minute: "2-digit", month: "short", day: "numeric", timeZoneName: "short" });
}
const strategies: Record<string, [string, string]> = {
  S4_SQUEEZE_LIBERAL: ["Breakout after a quiet period", "Looks for price to break its recent range after volatility has narrowed."],
  S4_SQUEEZE_BREAK: ["Breakout after a quiet period", "Looks for price to break its recent range after volatility has narrowed."],
  S11_EMA_TREND_STRICT: ["Following a trend", "Looks for a pullback in an existing moving-average trend."],
  S11_EMA_TREND_LIBERAL: ["Following a trend", "Looks for a pullback in an existing moving-average trend."],
  MOMENTUM_BURST: ["Price moving quickly", "Looks for strong trading activity and a break of recent prices."],
  SESSION_BREAKOUT: ["Breaking the session range", "Looks for price to move outside its recent trading range."],
  FORCED_FLOW_FADE: ["Possible reversal after position unwinding", "Looks for a sharp move and falling open interest."],
  MEAN_REVERT_VWAP: ["Price returning toward its average", "Looks for an unusually large move away from a traded-volume average."],
  VOL_CLIMAX_FADE: ["Possible reversal after heavy trading", "Looks for unusually high volume and a price move that may be exhausted."],
  BB_STRETCH_REVERT: ["Price stretched from its average", "Looks for a price move outside its usual volatility range."],
};
export function strategy(id?: string) {
  return (id && strategies[id]) || ["Strategy details", "The engine has not supplied a plain-language rule for this strategy."];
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
  guardian: "The trade guardian took a safety action.",
  unknown: "Order status unknown. Do not place another order until the original order is confirmed.",
  core_stop: "Stop-loss reached",
  core_tp_rr: "Profit target reached",
  core_time_stop: "Maximum holding time reached",
  "full_tp_2.5r": "Profit target reached",
  manual_kill: "Stopped by the operator",
  momentum_fade: "Momentum weakened",
  exchange_flat: "Exchange reports no open position",
  stale_72h: "Trade held too long",
};
export function reason(code?: string) {
  if (!code) return "No reason reported by the engine.";
  if (/UNKNOWN|unknown execution/i.test(code)) return reasons.unknown;
  const floor = code.match(/^below_floor_(\d+)$/);
  if (floor) return `Needs ${floor[1]} more rule-score points.`;
  return reasons[code.toLowerCase()] || "See the technical details for the engine's reason.";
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
  return raw ? states[raw.toUpperCase()] || "Checking engine status" : MISSING;
}
export function direction(side?: string) {
  return side === "LONG" ? "Price expected to rise" : side === "SHORT" ? "Price expected to fall" : "No direction confirmed";
}
export function sessionName(raw?: string) {
  return ({ asia: "Asia session band", london: "London session band", us: "US session band", late_us: "Late US session band", CORE_1H: "Hourly checks" } as Record<string, string>)[raw ?? ""] || MISSING;
}
