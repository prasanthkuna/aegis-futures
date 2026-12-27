package config

// Core swing mode — validated BTC/ETH/SOL 1h strategies (90d+180d), plus a
// Demo-only top-20 soak expansion that reuses the same S4/S11 playbooks.

const (
	CoreSwing5mKeep       = 800 // ~66h of 5m bars for 1h indicators
	CoreSwing1hBars       = 12  // 12 × 5m = 1h
	CoreSwingMaxHoldHrs   = 36
	CoreSwingMaxSpreadBps = 12.0
	CoreSwingRiskPct      = 2.0 // % of active capital per trade
)

// TradingMode values for Snapshot.TradingMode.
const (
	TradingModeAltScan   = "alt_scan"
	TradingModeCoreSwing = "core_swing"
)

const (
	CohortCoreValidated = "core_validated"
	CohortDemoSoak      = "demo_soak"
)

// CoreSwingSpec is the fixed prod playbook per symbol.
type CoreSwingSpec struct {
	Symbol      string
	Playbook    string
	StopATR     float64
	TargetRR    float64
	Cohort      string
	EvalLiberal bool // S4/S11 variant flags handled in signal package
}

// Core-validated BTC/ETH/SOL specs stay frozen. Demo soak coins reuse the same
// S4/S11 rules with deliberate per-coin stop ATR / target RR, not new entries.
var coreSwingSpecs = map[string]CoreSwingSpec{
	"BTCUSDT":      {Symbol: "BTCUSDT", Playbook: "S4_SQUEEZE_LIBERAL", StopATR: 1.4, TargetRR: 4.0, Cohort: CohortCoreValidated},
	"SOLUSDT":      {Symbol: "SOLUSDT", Playbook: "S4_SQUEEZE_LIBERAL", StopATR: 1.8, TargetRR: 4.0, Cohort: CohortCoreValidated},
	"ETHUSDT":      {Symbol: "ETHUSDT", Playbook: "S11_EMA_TREND_STRICT", StopATR: 1.8, TargetRR: 4.0, Cohort: CohortCoreValidated},
	"XRPUSDT":      {Symbol: "XRPUSDT", Playbook: "S11_EMA_TREND_STRICT", StopATR: 1.6, TargetRR: 4.0, Cohort: CohortDemoSoak},
	"BNBUSDT":      {Symbol: "BNBUSDT", Playbook: "S11_EMA_TREND_STRICT", StopATR: 1.5, TargetRR: 4.0, Cohort: CohortDemoSoak},
	"DOGEUSDT":     {Symbol: "DOGEUSDT", Playbook: "S4_SQUEEZE_LIBERAL", StopATR: 2.0, TargetRR: 4.0, Cohort: CohortDemoSoak},
	"ZECUSDT":      {Symbol: "ZECUSDT", Playbook: "S4_SQUEEZE_LIBERAL", StopATR: 1.8, TargetRR: 4.0, Cohort: CohortDemoSoak},
	"1000PEPEUSDT": {Symbol: "1000PEPEUSDT", Playbook: "S4_SQUEEZE_LIBERAL", StopATR: 2.2, TargetRR: 4.0, Cohort: CohortDemoSoak},
	"ADAUSDT":      {Symbol: "ADAUSDT", Playbook: "S11_EMA_TREND_STRICT", StopATR: 1.7, TargetRR: 4.0, Cohort: CohortDemoSoak},
	"NEARUSDT":     {Symbol: "NEARUSDT", Playbook: "S4_SQUEEZE_LIBERAL", StopATR: 1.8, TargetRR: 4.0, Cohort: CohortDemoSoak},
	"ENAUSDT":      {Symbol: "ENAUSDT", Playbook: "S4_SQUEEZE_LIBERAL", StopATR: 2.0, TargetRR: 4.0, Cohort: CohortDemoSoak},
	"LINKUSDT":     {Symbol: "LINKUSDT", Playbook: "S11_EMA_TREND_STRICT", StopATR: 1.7, TargetRR: 4.0, Cohort: CohortDemoSoak},
	"TAOUSDT":      {Symbol: "TAOUSDT", Playbook: "S4_SQUEEZE_LIBERAL", StopATR: 2.0, TargetRR: 4.0, Cohort: CohortDemoSoak},
	"LTCUSDT":      {Symbol: "LTCUSDT", Playbook: "S11_EMA_TREND_STRICT", StopATR: 1.6, TargetRR: 4.0, Cohort: CohortDemoSoak},
	"BCHUSDT":      {Symbol: "BCHUSDT", Playbook: "S11_EMA_TREND_STRICT", StopATR: 1.6, TargetRR: 4.0, Cohort: CohortDemoSoak},
	"FILUSDT":      {Symbol: "FILUSDT", Playbook: "S4_SQUEEZE_LIBERAL", StopATR: 1.8, TargetRR: 4.0, Cohort: CohortDemoSoak},
	"INJUSDT":      {Symbol: "INJUSDT", Playbook: "S4_SQUEEZE_LIBERAL", StopATR: 1.8, TargetRR: 4.0, Cohort: CohortDemoSoak},
	"XLMUSDT":      {Symbol: "XLMUSDT", Playbook: "S11_EMA_TREND_STRICT", StopATR: 1.7, TargetRR: 4.0, Cohort: CohortDemoSoak},
	"ARBUSDT":      {Symbol: "ARBUSDT", Playbook: "S4_SQUEEZE_LIBERAL", StopATR: 1.8, TargetRR: 4.0, Cohort: CohortDemoSoak},
	"ETCUSDT":      {Symbol: "ETCUSDT", Playbook: "S11_EMA_TREND_STRICT", StopATR: 1.7, TargetRR: 4.0, Cohort: CohortDemoSoak},
}

// DemoCoreSwingUniverse is the verified top-20 Demo USDT perpetual soak set.
var DemoCoreSwingUniverse = []string{
	"BTCUSDT", "ETHUSDT", "SOLUSDT", "XRPUSDT", "BNBUSDT",
	"DOGEUSDT", "ZECUSDT", "1000PEPEUSDT", "ADAUSDT", "NEARUSDT",
	"ENAUSDT", "LINKUSDT", "TAOUSDT", "LTCUSDT", "BCHUSDT",
	"FILUSDT", "INJUSDT", "XLMUSDT", "ARBUSDT", "ETCUSDT",
}

func CoreSwingSpecFor(symbol string) (CoreSwingSpec, bool) {
	s, ok := coreSwingSpecs[symbol]
	return s, ok
}

func CoreValidatedSymbols() []string {
	return append([]string(nil), AlwaysInclude...)
}

func IsCoreValidatedSymbol(symbol string) bool {
	for _, c := range AlwaysInclude {
		if c == symbol {
			return true
		}
	}
	return false
}

func CohortForSymbol(symbol string) string {
	if spec, ok := CoreSwingSpecFor(symbol); ok && spec.Cohort != "" {
		return spec.Cohort
	}
	if IsCoreValidatedSymbol(symbol) {
		return CohortCoreValidated
	}
	return CohortDemoSoak
}

// CoreSwingSymbols is BTC/ETH/SOL on mainnet. Demo/testnet expands to the
// verified top-20 soak universe. Mainnet stays scoped to the validated three.
func CoreSwingSymbols() []string {
	if IsDemoNetwork() {
		return append([]string(nil), DemoCoreSwingUniverse...)
	}
	return CoreValidatedSymbols()
}

var (
	coreSwingEnabled    bool
	coreSwingAggressive bool
)

// SetCoreSwingMode sets runtime flags (from secrets at startup).
func SetCoreSwingMode(enabled, aggressive bool) {
	coreSwingEnabled = enabled
	coreSwingAggressive = aggressive
}

func IsCoreSwingMode() bool       { return coreSwingEnabled }
func IsCoreSwingAggressive() bool { return coreSwingAggressive }

// CoreSwingConservativeSnapshot — start here: $200, $4 risk, 5x, max 4/day.
func CoreSwingConservativeSnapshot() Snapshot {
	return Snapshot{
		TradingMode:        TradingModeCoreSwing,
		AccountCapitalUSD:  500,
		ActiveCapitalUSD:   500,
		RiskPerTradeUSD:    4.0,
		MaxLeverage:        5,
		MarginType:         RequiredMarginType,
		MaxOpenPositions:   1,
		MaxTradesPerDay:    4,
		MinTradesPerDay:    0,
		TargetTradesPerDay: 2,
		DailyHardStopUSD:   12,
		WeeklyHardStopUSD:  30,
		MinTradeScore:      0,
	}
}

// CoreSwingAggressiveSnapshot — enable after live validation (AegisAggressiveMode=1).
func CoreSwingAggressiveSnapshot() Snapshot {
	return Snapshot{
		TradingMode:        TradingModeCoreSwing,
		AccountCapitalUSD:  500,
		ActiveCapitalUSD:   500,
		RiskPerTradeUSD:    5.0,
		MaxLeverage:        5,
		MarginType:         RequiredMarginType,
		MaxOpenPositions:   1,
		MaxTradesPerDay:    4,
		MinTradesPerDay:    0,
		TargetTradesPerDay: 2,
		DailyHardStopUSD:   15,
		WeeklyHardStopUSD:  40,
		MinTradeScore:      0,
	}
}

func ApplyCoreSwingLiveConfig() {
	if coreSwingAggressive {
		Live.Apply(CoreSwingAggressiveSnapshot())
	} else {
		Live.Apply(CoreSwingConservativeSnapshot())
	}
}

// EnforceCoreSwingSafety re-applies locked core-swing safety after a settings
// save so operator updates cannot silently override max-open=1, isolated
// margin, leverage cap, or the Demo soak daily-cap exemption.
func EnforceCoreSwingSafety() {
	if !coreSwingEnabled {
		return
	}
	snap := Live.Get()
	snap.TradingMode = TradingModeCoreSwing
	snap.MaxOpenPositions = 1
	snap.MaxLeverage = CapLeverage(snap.MaxLeverage)
	snap.MarginType = RequiredMarginType
	if snap.ActiveCapitalUSD <= 0 || snap.ActiveCapitalUSD > AccountCapitalUSD {
		snap.ActiveCapitalUSD = ActiveCapitalUSD
	}
	if snap.AccountCapitalUSD <= 0 || snap.AccountCapitalUSD > AccountCapitalUSD {
		snap.AccountCapitalUSD = AccountCapitalUSD
	}
	Live.Apply(snap)
}
