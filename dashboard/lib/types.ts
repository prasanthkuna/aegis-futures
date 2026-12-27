export type PnLBucket = {
  realizedPnl: number;
  feesPaid: number;
  fundingPaid: number;
  netPnlAfterFees: number;
  todayPnl: number;
  weeklyPnl: number;
  unrealizedPnl: number;
  walletBalance?: number;
};

export type ReconciliationDelta = {
  realizedPnl: number;
  feesPaid: number;
  fundingPaid: number;
  netPnl: number;
};

export type Summary = {
  accountVerified?: boolean;
  safetyVerified?: boolean;
  unresolvedOrders?: number;
  reconcilingPositions?: number;
  incomeVerified?: boolean;
  equity?: number;
  ledgerVerified?: boolean;
  reconciliationVerified?: boolean;
  mode: string;
  env?: string;
  botStatus: string;
  activeCapitalUsd: number;
  allocatedStrategyCapital?: number;
  accountBalance: number;
  availableMargin: number;
  openPnl: number;
  realizedPnl: number;
  netPnlAfterFees: number;
  todayPnl: number;
  weeklyPnl: number;
  feesPaid: number;
  fundingPaid: number;
  depositsTransfers?: number;
  walletBalance?: number;
  exchangeWalletBalance?: number;
  unrealizedPnl?: number;
  currentDrawdown: number;
  killSwitchActive: boolean;
  lastTradeSymbol: string;
  hasOpenPosition: boolean;
  tradingEnabled: boolean;
  testnet: boolean;
  exchange?: PnLBucket;
  ledger?: PnLBucket;
  reconciliation?: ReconciliationDelta;
  earlierActivity?: PnLBucket;
  strategyExchange?: PnLBucket;
  strategyReconciliation?: ReconciliationDelta;
  openPositionFees?: number;
  openPositionFunding?: number;
  leftoverFillRealized?: number;
  leftoverFillFees?: number;
  reconciliationNote?: string;
};

export type ScoreComponents = {
  volume: number;
  cvd: number;
  structure: number;
  context: number;
  depth: number;
  session: number;
};

export type RadarRegime = {
  label: string;
  summary: string;
  tradeCount: number;
  watchCount: number;
  skipCount: number;
  maxScore: number;
  medianSurge: number;
  btcChange5mPct: number;
};

export type RuleCheck = {
  name: string;
  pass: boolean;
  value: number;
  target: number;
  detail: string;
};

export type ProSignal = {
  rank: number;
  symbol: string;
  side: string;
  strength: number;
  playbook: string;
  session: string;
  price: number;
  spreadBps: number;
  quoteVolume24h: number;
  isCore: boolean;
  willFire: boolean;
  canExecute: boolean;
  blockReason?: string;
  tier: string;
  gapToFloor: number;
  playbookTriggered: boolean;
  weakestLink: string;
  cohort?: string;
  readiness?: number;
  ruleChecks?: RuleCheck[];
  nextBarCheck?: string;
  waitReason?: string;
  components: ScoreComponents;
  extra: {
    vwapDevPct: number;
    atr: number;
    ema9: number;
    faTilt: number;
    btcRegime: string;
    takerFlow: string;
    cvdState: string;
  };
};

export type EngineHeartbeat = {
  lastScanAt: string;
  symbolsScanned: number;
  candidates: number;
  aboveFloor: number;
  nearMissCount: number;
  willFireCount: number;
  maxStrength: number;
  medianStrength: number;
  flatCvdCount: number;
  marketDataHealthy: boolean;
  botState: string;
  universeSize: number;
  scanStalled?: boolean;
};

export type SignalFeedEvent = {
  at: string;
  kind: string;
  symbol?: string;
  strength?: number;
  playbook?: string;
  message: string;
  level?: string;
  source?: string;
};

export type PlaybookStat = {
  playbook: string;
  trades: number;
  winRate: number;
  avgR: number;
  netPnl: number;
  bestSession?: string;
};

export type SessionCockpit = {
  session: string;
  floor: number;
  tradesToday: number;
  minTradesPerDay: number;
  maxTradesPerDay: number;
  targetTradesPerDay: number;
  activePlaybooks: string[];
  btcChange5mPct: number;
  armed: boolean;
  tradingEnabled: boolean;
  regimeLabel: string;
  signalCount: number;
  nextFloorDrop?: string;
};

export type SignalsData = {
  universe: ProSignal[];
  signals: ProSignal[];
  nearMiss: ProSignal[];
  session: SessionCockpit;
  floor: number;
  regime: RadarRegime;
  heartbeat: EngineHeartbeat;
  narrative: string;
};

export type PositionLive = {
  exchangeVerified?: boolean;
  protectionVerified?: boolean;
  adlVerified?: boolean;
  riskUsd?: number;
  marginType?: string;
  symbol: string;
  side: string;
  entryPrice: number;
  markPrice: number;
  quantity: number;
  remainingQty: number;
  leverage: number;
  stopPrice: number;
  trailPrice?: number;
  takeProfitPrice: number;
  unrealizedPnl: number;
  rMultiple: number;
  holdSec: number;
  playbook: string;
  strengthAtEntry: number;
  exitPhase: string;
  peakR: number;
  rulesArmed: string[];
  partialPctDone: number;
  guardianStatus: string;
  paper?: boolean;
  liquidationPrice?: number;
  clientOrderId?: string;
  stopOrderId?: number;
  tpOrderId?: number;
  targetOrderId?: number;
  currentR?: number;
  heldSeconds?: number;
  maxHoldSeconds?: number;
  adlQuantile?: number;
  thesis?: string;
};

export type PositionLiveData = {
  verified?: boolean;
  hasPosition: boolean;
  position: PositionLive;
};

export type ClosedTrade = {
  id: number;
  symbol: string;
  side: string;
  entryTime: string;
  exitTime?: string;
  entryPrice: number;
  exitPrice?: number;
  quantity: number;
  grossPnl: number;
  fees: number;
  funding: number;
  netPnl: number;
  rMultiple: number;
  exitReason: string;
  tradeScore: number;
  session?: string;
  playbook?: string;
  mode?: string;
  holdSeconds?: number;
  slippage?: number;
  cohort?: string;
  environment?: string;
};

export type RiskEvent = {
  id: number;
  timestamp: string;
  severity: string;
  type: string;
  symbol?: string;
  message: string;
  actionTaken?: string;
  resolved: boolean;
  count?: number;
  title?: string;
};

export type BotConfig = {
  accountCapitalUsd: number;
  activeCapitalUsd: number;
  maxLeverage: number;
  riskPerTradeUsd: number;
  maxOpenPositions: number;
  maxTradesPerDay: number;
  dailyHardStopUsd: number;
  weeklyHardStopUsd: number;
  minTradeScore: number;
  dailyTradeCapActive?: boolean;
  demoSoakUntil?: string;
  tradingMode?: string;
  testnet?: boolean;
  configuredMaxTradesPerDay?: number;
};

export type StrategyTruth = {
  winRate: number;
  avgWin: number;
  avgLoss: number;
  profitFactor: number;
  expectancyAfterFees: number;
  maxDrawdown: number;
  closedTradeCount: number;
};

export type BotStatus = {
  state: string;
  tradingMode?: string;
  tradingEnabled: boolean;
  paperMode?: boolean;
  paused: boolean;
  armed: boolean;
  universeSize: number;
  aggressive?: boolean;
  liveExecutionWired?: boolean;
  liveOrderAttempts?: number;
  testnet?: boolean;
  env?: string;
};

export type StrategyRadarRow = {
  symbol: string;
  playbook: string;
  cohort: string;
  side: string;
  readiness: number;
  ruleChecks: RuleCheck[];
  quoteVolume24h: number;
  spreadBps: number;
  atr: number;
  blockReason: string;
  waitReason: string;
  nextBarCheck: string;
  price: number;
  triggered: boolean;
};

export type StrategyRadarData = {
  items: StrategyRadarRow[];
  generatedAt: string;
  universeSize: number;
  maxOpenPositions: number;
  demo: boolean;
};

export type TournamentScorecard = {
  start_balance?: number;
  conservative_growth_30d_pct?: number;
  median_30d_balance?: number;
  p05_ending_balance?: number;
  worst_rolling_30d_balance?: number;
  freq_reach_1000_before_250?: number;
  freq_lose_half_bankroll?: number;
  worst_drawdown_pct?: number;
  trade_count?: number;
  net_profit_per_trade?: number;
  expectancy_ci_low?: number;
  expectancy_ci_high?: number;
  deflated_sharpe?: number;
};

export type TournamentRound = {
  round: number;
  name: string;
  status: string;
  note?: string;
};

export type TournamentCandidate = {
  spec: { id: string; name?: string };
  scorecard: TournamentScorecard;
  rounds: TournamentRound[];
  holdout?: { status?: string; scorecard?: TournamentScorecard };
};

export type TournamentReport = {
  generated_at?: string;
  candidates?: TournamentCandidate[];
  exit_comparisons?: {
    candidate: string;
    fixed_tp_trades: number;
    fixed_tp_mean_return: number;
    trend_trades: number;
    trend_mean_return: number;
    chosen: string;
  }[];
  decision?: {
    winner?: string;
    funding_recommendation?: string;
    rationale?: string;
  };
};

export type TournamentAPI = {
  available: boolean;
  reason?: string;
  source?: string;
  report?: TournamentReport;
  candidates: string[];
  decision?: string;
  generatedAt?: string;
};

export type CohortRollup = {
  cohort: string;
  trades: number;
  wins: number;
  netPnl: number;
  fees: number;
  funding: number;
  grossPnl: number;
  avgR: number;
};

export type AttributionData = {
  mode: string;
  coreValidated: CohortRollup;
  demoSoak: CohortRollup;
  ledger: PnLBucket;
  exchange: PnLBucket;
  reconciliation: ReconciliationDelta;
};

export type PolarPostRow = {
  PostID?: string;
  postId?: string;
  Author?: string;
  author?: string;
  Status?: string;
  status?: string;
  Reason?: string;
  reason?: string;
  Symbol?: string;
  symbol?: string;
  Side?: string;
  side?: string;
  SignalRef?: string;
  signalRef?: string;
  CreatedAt?: string;
  createdAt?: string;
};

export type PolarFeed = {
  healthy: boolean;
  reason?: string;
  source?: string;
  xPollEnabled?: boolean;
  lastPostId?: string;
  lastReceivedAt?: string;
  lastPollAt?: string;
  lastError?: string;
  peakEquity?: number;
  lastEquity?: number;
  drawdownHalted?: boolean;
  pendingPostId?: string;
  pendingSymbol?: string;
  posts?: PolarPostRow[];
  strategy?: string;
  backtestNote?: string;
};

export type DashboardTab = "overview" | "strategy" | "scorecard" | "position" | "history" | "safety" | "settings";
