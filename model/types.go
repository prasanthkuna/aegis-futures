package model

type BotState string

const (
	StateIdle         BotState = "IDLE"
	StateScanning     BotState = "SCANNING"
	StateSetupFound   BotState = "SETUP_FOUND"
	StateRiskChecking BotState = "RISK_CHECKING"
	StateOrderPlacing BotState = "ORDER_PLACING"
	StateEntryPending BotState = "ENTRY_PENDING"
	StateEntryFilled  BotState = "ENTRY_FILLED"
	StateStopPlacing  BotState = "STOP_PLACING"
	StateInPosition   BotState = "IN_POSITION"
	StateExitPending  BotState = "EXIT_PENDING"
	StateClosed       BotState = "CLOSED"
	StateCooldown     BotState = "COOLDOWN"
	StatePaused       BotState = "PAUSED"
	StateError        BotState = "ERROR"
	StateKillSwitch   BotState = "KILL_SWITCH"
)

type Side string

const (
	SideLong  Side = "LONG"
	SideShort Side = "SHORT"
)

type OpenPositionView struct {
	Symbol             string  `json:"symbol"`
	Side               Side    `json:"side"`
	EntryPrice         float64 `json:"entryPrice"`
	CurrentPrice       float64 `json:"currentPrice"`
	Quantity           float64 `json:"quantity"`
	Leverage           int     `json:"leverage"`
	StopPrice          float64 `json:"stopPrice"`
	TakeProfitPrice    float64 `json:"takeProfitPrice"`
	UnrealizedPnL      float64 `json:"unrealizedPnl"`
	FeesSoFar          float64 `json:"feesSoFar"`
	RMultiple          float64 `json:"rMultiple"`
	TimeInTradeSec     int64   `json:"timeInTradeSec"`
	GuardianStatus     string  `json:"guardianStatus"`
	Verified           bool    `json:"verified"`
	ExchangeVerified   bool    `json:"exchangeVerified"`
	ProtectionVerified bool    `json:"protectionVerified"`
}

type PnLBucket struct {
	RealizedPnL     float64 `json:"realizedPnl"`
	FeesPaid        float64 `json:"feesPaid"`
	FundingPaid     float64 `json:"fundingPaid"`
	NetPnLAfterFees float64 `json:"netPnlAfterFees"`
	TodayPnL        float64 `json:"todayPnl"`
	WeeklyPnL       float64 `json:"weeklyPnl"`
	UnrealizedPnL   float64 `json:"unrealizedPnl"`
	WalletBalance   float64 `json:"walletBalance,omitempty"`
}

type ReconciliationDelta struct {
	RealizedPnL float64 `json:"realizedPnl"`
	FeesPaid    float64 `json:"feesPaid"`
	FundingPaid float64 `json:"fundingPaid"`
	NetPnL      float64 `json:"netPnl"`
}

type DashboardSummary struct {
	SafetyVerified           bool                `json:"safetyVerified"`
	UnresolvedOrders         int                 `json:"unresolvedOrders"`
	ReconcilingPositions     int                 `json:"reconcilingPositions"`
	IncomeVerified           bool                `json:"incomeVerified"`
	AccountVerified          bool                `json:"accountVerified"`
	LedgerVerified           bool                `json:"ledgerVerified"`
	ReconciliationVerified   bool                `json:"reconciliationVerified"`
	Equity                   *float64            `json:"equity,omitempty"`
	Mode                     string              `json:"mode"`
	Env                      string              `json:"env"`
	BotStatus                string              `json:"botStatus"`
	ActiveCapitalUsd         float64             `json:"activeCapitalUsd"`
	AllocatedStrategyCapital float64             `json:"allocatedStrategyCapital"`
	AccountBalance           float64             `json:"accountBalance"`
	AvailableMargin          float64             `json:"availableMargin"`
	OpenPnL                  float64             `json:"openPnl"`
	RealizedPnL              float64             `json:"realizedPnl"`
	NetPnLAfterFees          float64             `json:"netPnlAfterFees"`
	TodayPnL                 float64             `json:"todayPnl"`
	WeeklyPnL                float64             `json:"weeklyPnl"`
	FeesPaid                 float64             `json:"feesPaid"`
	FundingPaid              float64             `json:"fundingPaid"`
	DepositsTransfers        float64             `json:"depositsTransfers"`
	WalletBalance            float64             `json:"walletBalance"`
	ExchangeWalletBalance    float64             `json:"exchangeWalletBalance"`
	UnrealizedPnL            float64             `json:"unrealizedPnl"`
	CurrentDrawdown          float64             `json:"currentDrawdown"`
	KillSwitchActive         bool                `json:"killSwitchActive"`
	LastTradeSymbol          string              `json:"lastTradeSymbol"`
	HasOpenPosition          bool                `json:"hasOpenPosition"`
	TradingEnabled           bool                `json:"tradingEnabled"`
	Testnet                  bool                `json:"testnet"`
	Exchange                 PnLBucket           `json:"exchange"`
	Ledger                   PnLBucket           `json:"ledger"`
	Reconciliation           ReconciliationDelta `json:"reconciliation"`
	EarlierActivity          PnLBucket           `json:"earlierActivity"`
	StrategyExchange         PnLBucket           `json:"strategyExchange"`
	StrategyReconciliation   ReconciliationDelta `json:"strategyReconciliation"`
	OpenPositionFees         float64             `json:"openPositionFees"`
	OpenPositionFunding      float64             `json:"openPositionFunding"`
	LeftoverFillRealized     float64             `json:"leftoverFillRealized"`
	LeftoverFillFees         float64             `json:"leftoverFillFees"`
	ReconciliationNote       string              `json:"reconciliationNote,omitempty"`
}
