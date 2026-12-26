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
  return new Date(s).toLocaleString(undefined, { hour: "2-digit", minute: "2-digit", month: "short", day: "numeric", timeZoneName: "short" });
}
export function holdLabel(seconds?: number) {
  if (typeof seconds !== "number" || !Number.isFinite(seconds) || seconds < 0) return MISSING;
  const h = Math.floor(seconds / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  return `${h}h ${m}m`;
}

const strategies: Record<string, [string, string]> = {
  S4_SQUEEZE_LIBERAL: [eli("S4 Squeeze Breakout", "quiet price coil before a fast move"), "Looks for price to leave a tight recent range after volatility has narrowed."],
  S4_SQUEEZE_BREAK: [eli("S4 Squeeze Breakout", "quiet price coil before a fast move"), "Looks for price to leave a tight recent range after volatility has narrowed."],
  S11_EMA_TREND_STRICT: [eli("S11 EMA Trend Pullback", "buying a quick dip inside an uptrend"), "Looks for a pullback toward the fast moving average while the slower trend is intact."],
  S11_EMA_TREND_LIBERAL: [eli("S11 EMA Trend Pullback", "buying a quick dip inside an uptrend"), "Looks for a pullback toward the fast moving average while the slower trend is intact."],
  MOMENTUM_BURST: [eli("Momentum Burst", "price moving quickly with heavy trading"), "Looks for strong trading activity and a break of recent prices."],
  SESSION_BREAKOUT: [eli("Session Breakout", "breaking the session range"), "Looks for price to move outside its recent trading range."],
  FORCED_FLOW_FADE: [eli("Forced Flow Fade", "possible reversal after position unwinding"), "Looks for a sharp move and falling open interest."],
  MEAN_REVERT_VWAP: [eli("VWAP Mean Revert", "price returning toward its average"), "Looks for an unusually large move away from a traded-volume average."],
  VOL_CLIMAX_FADE: [eli("Volume Climax Fade", "possible reversal after heavy trading"), "Looks for unusually high volume and a price move that may be exhausted."],
  BB_STRETCH_REVERT: [eli("Bollinger Stretch Revert", "price stretched from its average"), "Looks for a price move outside its usual volatility range."],
};
export function strategy(id?: string) {
  return (id && strategies[id]) || [eli("Strategy", "named rule set the engine is using"), "The engine has not supplied a plain-language rule for this strategy."];
}

export function ruleCheckLabel(name?: string, detail?: string) {
  const labels: Record<string, string> = {
    atr_squeeze: eli("ATR Squeeze", "ATR vs 20-bar min × 1.18, the quiet-coil test"),
    range_break: eli("Range Break", "close vs the prior 10-bar high or low"),
    ema21_side: eli("EMA21 Side", "close vs the 21-bar average for direction"),
    ema_trend: eli("EMA Trend", "EMA12 vs EMA48 for uptrend or downtrend"),
    pullback_band: eli("Pullback Band", "close vs the EMA12 dip-entry zone"),
    rsi_band: eli("RSI Band", "RSI sitting in the pullback entry zone"),
  };
  if (name && labels[name]) return labels[name];
  if (detail) return eli(detail, "live rule check from the assigned strategy");
  return eli("Rule Check", "one live condition the strategy is waiting on");
}

export function cohortLabel(cohort?: string) {
  if (cohort === "core_validated") return eli("Core Validated", "BTC/ETH/SOL strategies already checked on longer history");
  if (cohort === "demo_soak") return eli("Top-20 Soak", "extra Demo coins watched with the same S4/S11 rules");
  return eli("Cohort", "which research group this coin belongs to");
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
  if (e.type === "guardian" && action === "emergency_close") return "Guardian emergency close (safety flatten of the open trade)";
  if (e.type === "guardian" && action === "reconcile_close") return "Guardian reconciled a flat exchange position (books matched a closed trade)";
  if (e.type === "guardian" && /missing_exchange_stop/i.test(message)) return "Guardian found a missing exchange stop (protective order was not on the book)";
  if (e.type === "guardian") return `Guardian safety check failed (${message || "no detail supplied"})`;
  if (e.type === "stop_failed") return "Protective stop could not be placed (trade protection failed)";
  if (e.type === "tp_failed") return "Profit-target order could not be placed (take-profit order failed)";
  if (e.type === "state_mismatch") return "Saved position and exchange position disagree (records need a check)";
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
  return eli(`Engine State: ${raw}`, plain);
}
export function direction(side?: string) {
  return side === "LONG" ? "Price expected to rise" : side === "SHORT" ? "Price expected to fall" : "No direction confirmed";
}
export function sessionName(raw?: string) {
  const labels: Record<string, string> = {
    asia: eli("Asia Session Band", "engine clock window, not verified exchange hours"),
    london: eli("London Session Band", "engine clock window, not verified exchange hours"),
    us: eli("US Session Band", "engine clock window, not verified exchange hours"),
    late_us: eli("Late US Session Band", "engine clock window, not verified exchange hours"),
    CORE_1H: eli("Hourly Checks", "core-swing strategies re-evaluate on each closed 1h bar"),
  };
  return labels[raw ?? ""] || MISSING;
}

export const L = {
  exchangeWallet: eli("Exchange Wallet Balance", "cash the exchange says is in the futures wallet"),
  allocated: eli("Allocated Strategy Capital", "the $500 bankroll this bot is allowed to use"),
  available: eli("Available Margin", "wallet cash not locked in the open trade"),
  unrealized: eli("Unrealized P/L", "open trade profit or loss before closing"),
  realized: eli("Realized P/L", "locked-in profit or loss from closed trades"),
  net: eli("Net P/L After Fees", "closed profit or loss after trading costs"),
  today: eli("Today P/L", "closed result since UTC midnight"),
  week: eli("Weekly P/L", "closed result since the UTC week started"),
  fees: eli("Fees", "exchange commissions paid to open and close trades"),
  funding: eli("Funding", "periodic payments between long and short traders"),
  transfers: eli("Deposits and Transfers", "money moved in or out of the futures wallet"),
  drawdown: eli("Max Drawdown", "biggest peak-to-valley drop"),
  reconRealized: eli("Realized P/L Delta", "exchange total minus ledger total"),
  reconFees: eli("Fees Delta", "exchange fees minus ledger fees"),
  reconFunding: eli("Funding Delta", "exchange funding minus ledger funding"),
  reconNet: eli("Net P/L Delta", "exchange net minus ledger net"),
  entry: eli("Entry Price", "price the trade actually opened at"),
  mark: eli("Mark Price", "exchange reference price used for P/L"),
  stop: eli("Stop-Loss Price", "price that should close a losing trade"),
  target: eli("Take-Profit Price", "price that should close a winning trade"),
  liq: eli("Liquidation Price", "price where the exchange would force-close the trade"),
  r: eli("R-Multiple", "profit or loss measured in units of initial risk"),
  peakR: eli("Peak R", "best R-multiple reached while the trade was open"),
  hold: eli("Hold Time", "how long the trade has been open"),
  holdCap: eli("36h Hold Cap", "core-swing trades must close by 36 hours"),
  adl: eli("ADL Quantile", "how close you are to auto-deleveraging, 1–5"),
  atr: eli("ATR", "average recent price swing size"),
  spread: eli("Spread", "gap between buy and sell quotes, in bps"),
  volume: eli("24h Quote Volume", "USDT traded in the last day"),
  readiness: eli("Readiness", "0–100 score of how close the live rules are to firing"),
  slippage: eli("Slippage", "gap between planned price and actual fill price"),
  playbook: eli("Playbook", "the named strategy that opened the trade"),
  clientId: eli("Client Order ID", "Aegis ID sent with the entry order"),
  stopId: eli("Stop Order ID", "exchange ID of the live stop-loss order"),
  tpId: eli("Target Order ID", "exchange ID of the live take-profit order"),
  leverage: eli("Leverage", "how many times the position is larger than the margin"),
  qty: eli("Quantity", "coin amount still open"),
  tradesToday: eli("Trades Today", "entries counted since UTC midnight"),
  dailyCap: eli("Daily Trade Cap", "maximum new entries allowed today"),
  dailyLoss: eli("Daily Loss Limit", "today's closed-loss amount that pauses new trades"),
  weeklyLoss: eli("Weekly Loss Limit", "this week's closed-loss amount that pauses new trades"),
  risk: eli("Risk Per Trade", "planned dollar loss if the stop is hit"),
  maxOpen: eli("Max Open Positions", "how many trades may be open at once"),
  dsr: eli("Deflated Sharpe", "risk-adjusted return penalized for testing many ideas"),
  ci: eli("95% Bootstrap CI", "likely range of average profit per trade"),
  p1k: eli("P($1k before $250)", "share of 30-day paths that hit $1,000 before falling to $250"),
  pHalf: eli("P(−50%)", "share of paths that lose half the $500 bankroll"),
  growth: eli("30-day Survival-Adjusted Growth", "conservative 30-day growth after bad-path penalties"),
  median30: eli("Median 30-day Balance", "middle ending balance across 30-day windows"),
  p05: eli("5th Percentile 30-day Balance", "a bad-but-not-worst 30-day ending balance"),
  worst30: eli("Worst 30-day Balance", "lowest ending balance in any 30-day window"),
  trades: eli("Trades", "completed round-trips in the test"),
  netTrade: eli("Net / Trade", "average profit or loss after costs"),
  holdout: eli("Holdout Status", "whether the untouched final slice of history was scored"),
  decision: eli("Decision", "funding recommendation from the tournament"),
  coreRollup: eli("Core Validated", "BTC/ETH/SOL closed-trade results"),
  soakRollup: eli("Top-20 Demo Soak", "extra Demo coin closed-trade results"),
  overview: eli("Overview", "account, open trade, and reconciliation"),
  radarTab: eli("Strategy Radar", "one live row per coin and its rule checks"),
  scorecardTab: eli("Scorecard", "tournament and backtest survival results"),
  positionTab: eli("Position", "live trade attribution and order IDs"),
  historyTab: eli("Trade History", "closed trades with costs and exit reasons"),
  safetyTab: eli("Safety Alerts", "guardian and risk events"),
  settingsTab: eli("Settings", "engine risk limits the bot is actually using"),
  coin: eli("Coin", "the futures contract symbol"),
  cohort: eli("Cohort", "Core Validated vs Top-20 Soak group"),
  ruleChecks: eli("Live Rule Checks", "exact S4 or S11 conditions right now"),
  blockWait: eli("Block / Wait Reason", "why this coin is not entering yet"),
  nextBar: eli("Next 1h Bar Check", "when the hourly strategy re-evaluates"),
  candidate: eli("Candidate", "one tournament strategy under test"),
  knockout: eli("Knockout R1–R5", "which elimination rounds the candidate passed"),
  direction: eli("Direction", "long expects a rise, short expects a fall"),
  gross: eli("Gross P/L", "profit or loss before fees"),
  closedWhen: eli("When / Why Closed", "exit time and the engine's close reason"),
  filterCoin: eli("Filter Coin", "show only matching symbols"),
  sortBy: eli("Sort By", "order the closed-trade table"),
  exitTime: eli("Exit Time", "when the trade closed"),
  winRate: eli("Win Rate", "share of closed trades that made money"),
  profitFactor: eli("Profit Factor", "profit earned per $1 lost"),
  accountMode: eli("Account Mode", "practice, Demo exchange, or real money"),
  dataHealth: eli("Market Data Health", "whether live quotes are fresh enough to trade"),
  healthy: eli("Healthy", "engine reports fresh market data"),
  stale: eli("Stale", "last scan is older than the freshness window"),
  unhealthy: eli("Unhealthy", "engine reports a market-data problem"),
  unknownHealth: eli("Unavailable", "market status could not be confirmed"),
  fixedTpTrades: eli("Fixed TP Trades", "round-trips that used a fixed profit target"),
  fixedTpReturn: eli("Fixed TP Mean Return", "average result with the fixed target exit"),
  trendTrades: eli("Trend Trades", "round-trips that used the trend-following exit"),
  trendReturn: eli("Trend Mean Return", "average result with the trend exit"),
  chosenExit: eli("Chosen Exit", "which exit style the tournament kept"),
  severity: eli("Severity", "how serious the safety event is"),
  resolved: eli("Resolved", "whether the historical alert was closed out"),
  engineLog: eli("Engine Log", "lifecycle events from scans, entries, and exits"),
};
