# Aegis strategy tournament: BTCUSDT

Generated 2026-12-27T07:47:57Z. Real Binance USD-M history 2024-12-27 → 2026-12-27.

## Decision

- **Winner:** `c5_no_trade`
- **Funding recommendation:** `DO_NOT_FUND`
- Frozen challenger: `none` | frozen benchmark: `none`
- No candidate passed knockout rounds 1-4 on in-sample walk-forward data; No trade wins by default.

## $500 survival-adjusted scorecard (in-sample walk-forward, ranked by conservative growth)

| # | Candidate | Cons. growth 30d | Median 30d | P05 30d | Worst 30d | Reach $1000 before $250 | Lose half | Worst DD | Trades | Net/trade | Avg win | Avg loss | CI low | CI high | DSR | R1 | R2 | R3 | R4 | R5 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| 1 | `c5_no_trade` | 0.00% | $500.00 | $500.00 | $500.00 | 0.0% | 0.0% | 0.0% | 0 | $0.00 | $0.00 | $0.00 | $0.00 | $0.00 | 0.000 | PASS | PASS | PASS | PASS | PASS |
| 2 | `c3_donchian_4h+spot_demand_vs_oi` | -0.79% | $495.28 | $480.35 | $475.13 | 0.0% | 0.0% | 9.2% | 119 | $0.63 | $10.92 | $-2.99 | $-0.89 | $2.48 | 0.328 | PASS | FAIL | PASS | PASS | FAIL |
| 3 | `c4_ema200_rsi+spot_demand_vs_oi` | -1.81% | $498.50 | $464.90 | $448.16 | 0.0% | 0.0% | 15.3% | 263 | $-0.01 | $7.16 | $-3.49 | $-0.75 | $0.86 | 0.068 | PASS | FAIL | FAIL | FAIL | FAIL |
| 4 | `c2_btc_squeeze_flow+trend_channel+spot_demand_vs_oi` | -2.48% | $493.19 | $463.86 | $455.86 | 0.0% | 0.0% | 22.1% | 164 | $-0.33 | $14.29 | $-4.74 | $-1.65 | $0.72 | 0.067 | PASS | FAIL | FAIL | FAIL | FAIL |
| 5 | `c1_btc_s4_squeeze+trend_channel+spot_demand_vs_oi` | -5.37% | $476.14 | $438.27 | $422.82 | 0.0% | 12.2% | 54.7% | 365 | $-0.54 | $8.73 | $-3.27 | $-1.20 | $0.11 | 0.003 | PASS | FAIL | FAIL | FAIL | FAIL |

> Historical frequencies are empirical sample estimates from one realised BTC price path, not guaranteed future probabilities. Overlapping 30-day windows (one per start day) are NOT independent observations, so frequencies overstate effective sample size. First-passage frequencies use paths from each start day to the end of the evaluated window. Balances are trade-level (closed-trade) equity, not intra-trade mark-to-market.

## Untouched holdout (2026-09-08 → 2026-12-27, evaluated 0 time(s), frozen selections only)

- Not evaluated: no candidate was frozen, so the holdout stays untouched.

## Knockout detail

### `c5_no_trade`: No trade

Params hash `08e3490726a2dfa5` | timeframe 1h | entry `no_trade` | exit ``

- **Round 1 Research integrity: PASS** (zero-risk benchmark: no trades, no costs, balance stays $500)
- **Round 2 Profitability: PASS** (zero-risk benchmark: no trades, no costs, balance stays $500)
- **Round 3 Robustness: PASS** (zero-risk benchmark: no trades, no costs, balance stays $500)
- **Round 4 Capital protection ($500): PASS** (zero-risk benchmark: no trades, no costs, balance stays $500)
- **Round 5 Forward validation gate: PASS** (No trade needs no forward validation.)

### `c3_donchian_4h+spot_demand_vs_oi`: 4h Donchian 20/10 breakout +spot_demand_vs_oi

Params hash `f82eff15cafd08a8` | timeframe 4h | entry `donchian_20_breakout` | exit `trend_channel` | filter `spot_demand_vs_oi`

- **Round 1 Research integrity: PASS**
  - zero holdout leakage (last in-sample bar < holdout start): 2026-09-07T23:59:59Z (need < 2026-09-08T00:00:00Z) [pass]
  - no lookahead (signal recomputed on truncated history): 30/30 match (need all match) [pass]
  - frozen parameters: f82eff15cafd08a8 (need hash fixed before scoring) [pass]
- **Round 2 Profitability: FAIL**
  - trade count: 119 (need >= 30) [pass]
  - net expectancy per trade (USD): 0.63 (need > 0) [pass]
  - block-bootstrap 95% CI lower bound: -0.89 (need > 0) [FAIL]
  - deflated Sharpe (N=18): 0.328 (need >= 0.95) [FAIL]
- **Round 3 Robustness: PASS**
  - regimes with data (>=5 trades): 3 (need >= 2) [pass]
  - profitable regimes: bull 18 tr $-31.91; bear 25 tr $7.66; sideways 76 tr $99.28 (need >= 2 profitable, <= 1 losing) [pass]
  - stressed-cost net expectancy: 0.48 (need > 0) [pass]
- **Round 4 Capital protection ($500): PASS**
  - max drawdown %: 9.24 (need <= 30) [pass]
  - worst losing streak: 10 (need <= 12) [pass]
  - liquidations: 0 (need 0) [pass]
  - worst rolling 30-day balance: 475.13 (need >= 375) [pass]
  - freq lose half bankroll: 0.000 (need <= 0.05) [pass]
- **Round 5 Forward validation gate: FAIL** (Historical research edge and live Demo execution soak are separate. A 72h Demo execution soak validates plumbing (orders, stops, reconciliation) only, NOT profitable edge; edge needs >= 30 shadow trades with positive net expectancy and zero signal/replay parity mismatches.)
  - passed rounds 1-4: no (need yes) [FAIL]
- Ledger totals: ENTRY_FEE $-11.78, EXIT_FEE $-11.80, FUNDING $-0.58, REALIZED_PNL $99.19
- Stressed: 105 trades, net $50.06, net/trade $0.48, skipped map[filtered_spot_demand_vs_oi:15 min_notional_exceeds_risk_budget:14 stress_skipped_fill:15]
- Baseline skipped signals: map[filtered_spot_demand_vs_oi:13]

### `c4_ema200_rsi+spot_demand_vs_oi`: EMA200 + RSI pullback +spot_demand_vs_oi

Params hash `bc8c892e3f97af27` | timeframe 1h | entry `ema200_rsi_pullback` | exit `chandelier_trail` | filter `spot_demand_vs_oi`

- **Round 1 Research integrity: PASS**
  - zero holdout leakage (last in-sample bar < holdout start): 2026-09-07T23:59:59Z (need < 2026-09-08T00:00:00Z) [pass]
  - no lookahead (signal recomputed on truncated history): 30/30 match (need all match) [pass]
  - frozen parameters: bc8c892e3f97af27 (need hash fixed before scoring) [pass]
- **Round 2 Profitability: FAIL**
  - trade count: 263 (need >= 30) [pass]
  - net expectancy per trade (USD): -0.01 (need > 0) [FAIL]
  - block-bootstrap 95% CI lower bound: -0.75 (need > 0) [FAIL]
  - deflated Sharpe (N=18): 0.068 (need >= 0.95) [FAIL]
- **Round 3 Robustness: FAIL**
  - regimes with data (>=5 trades): 3 (need >= 2) [pass]
  - profitable regimes: bull 42 tr $-45.30; bear 50 tr $45.29; sideways 171 tr $-3.25 (need >= 2 profitable, <= 1 losing) [FAIL]
  - stressed-cost net expectancy: -0.60 (need > 0) [FAIL]
- **Round 4 Capital protection ($500): FAIL**
  - max drawdown %: 15.29 (need <= 30) [pass]
  - worst losing streak: 15 (need <= 12) [FAIL]
  - liquidations: 0 (need 0) [pass]
  - worst rolling 30-day balance: 448.16 (need >= 375) [pass]
  - freq lose half bankroll: 0.000 (need <= 0.05) [pass]
- **Round 5 Forward validation gate: FAIL** (Historical research edge and live Demo execution soak are separate. A 72h Demo execution soak validates plumbing (orders, stops, reconciliation) only, NOT profitable edge; edge needs >= 30 shadow trades with positive net expectancy and zero signal/replay parity mismatches.)
  - passed rounds 1-4: no (need yes) [FAIL]
- Ledger totals: ENTRY_FEE $-63.36, EXIT_FEE $-63.29, FUNDING $2.77, REALIZED_PNL $120.61
- Stressed: 232 trades, net $-138.76, net/trade $-0.60, skipped map[filtered_spot_demand_vs_oi:279 stress_skipped_fill:34]
- Baseline skipped signals: map[filtered_spot_demand_vs_oi:277]

### `c2_btc_squeeze_flow+trend_channel+spot_demand_vs_oi`: BTC squeeze + OI/volume flow [trend_channel] +spot_demand_vs_oi

Params hash `3449fce75bc5f87c` | timeframe 1h | entry `squeeze_oi_volume_flow` | exit `trend_channel` | filter `spot_demand_vs_oi`

- **Round 1 Research integrity: PASS**
  - zero holdout leakage (last in-sample bar < holdout start): 2026-09-07T23:59:59Z (need < 2026-09-08T00:00:00Z) [pass]
  - no lookahead (signal recomputed on truncated history): 30/30 match (need all match) [pass]
  - frozen parameters: 3449fce75bc5f87c (need hash fixed before scoring) [pass]
- **Round 2 Profitability: FAIL**
  - trade count: 164 (need >= 30) [pass]
  - net expectancy per trade (USD): -0.33 (need > 0) [FAIL]
  - block-bootstrap 95% CI lower bound: -1.65 (need > 0) [FAIL]
  - deflated Sharpe (N=18): 0.067 (need >= 0.95) [FAIL]
- **Round 3 Robustness: FAIL**
  - regimes with data (>=5 trades): 3 (need >= 2) [pass]
  - profitable regimes: bull 29 tr $-25.28; bear 42 tr $54.58; sideways 93 tr $-83.40 (need >= 2 profitable, <= 1 losing) [FAIL]
  - stressed-cost net expectancy: -0.96 (need > 0) [FAIL]
- **Round 4 Capital protection ($500): FAIL**
  - max drawdown %: 22.15 (need <= 30) [pass]
  - worst losing streak: 18 (need <= 12) [FAIL]
  - liquidations: 0 (need 0) [pass]
  - worst rolling 30-day balance: 455.86 (need >= 375) [pass]
  - freq lose half bankroll: 0.000 (need <= 0.05) [pass]
- **Round 5 Forward validation gate: FAIL** (Historical research edge and live Demo execution soak are separate. A 72h Demo execution soak validates plumbing (orders, stops, reconciliation) only, NOT profitable edge; edge needs >= 30 shadow trades with positive net expectancy and zero signal/replay parity mismatches.)
  - passed rounds 1-4: no (need yes) [FAIL]
- Ledger totals: ENTRY_FEE $-62.25, EXIT_FEE $-62.19, FUNDING $-0.24, REALIZED_PNL $70.58
- Stressed: 151 trades, net $-144.36, net/trade $-0.96, skipped map[filtered_spot_demand_vs_oi:43 stress_skipped_fill:17]
- Baseline skipped signals: map[filtered_spot_demand_vs_oi:43]

### `c1_btc_s4_squeeze+trend_channel+spot_demand_vs_oi`: BTC S4 squeeze (Aegis baseline) [trend_channel] +spot_demand_vs_oi

Params hash `2411c3df8b297f0d` | timeframe 1h | entry `s4_squeeze_liberal` | exit `trend_channel` | filter `spot_demand_vs_oi`

- **Round 1 Research integrity: PASS**
  - zero holdout leakage (last in-sample bar < holdout start): 2026-09-07T23:59:59Z (need < 2026-09-08T00:00:00Z) [pass]
  - no lookahead (signal recomputed on truncated history): 30/30 match (need all match) [pass]
  - frozen parameters: 2411c3df8b297f0d (need hash fixed before scoring) [pass]
- **Round 2 Profitability: FAIL**
  - trade count: 365 (need >= 30) [pass]
  - net expectancy per trade (USD): -0.54 (need > 0) [FAIL]
  - block-bootstrap 95% CI lower bound: -1.20 (need > 0) [FAIL]
  - deflated Sharpe (N=18): 0.003 (need >= 0.95) [FAIL]
- **Round 3 Robustness: FAIL**
  - regimes with data (>=5 trades): 3 (need >= 2) [pass]
  - profitable regimes: bull 59 tr $-68.26; bear 89 tr $48.94; sideways 217 tr $-178.29 (need >= 2 profitable, <= 1 losing) [FAIL]
  - stressed-cost net expectancy: -0.97 (need > 0) [FAIL]
- **Round 4 Capital protection ($500): FAIL**
  - max drawdown %: 54.67 (need <= 30) [FAIL]
  - worst losing streak: 16 (need <= 12) [FAIL]
  - liquidations: 0 (need 0) [pass]
  - worst rolling 30-day balance: 422.82 (need >= 375) [pass]
  - freq lose half bankroll: 0.122 (need <= 0.05) [FAIL]
- **Round 5 Forward validation gate: FAIL** (Historical research edge and live Demo execution soak are separate. A 72h Demo execution soak validates plumbing (orders, stops, reconciliation) only, NOT profitable edge; edge needs >= 30 shadow trades with positive net expectancy and zero signal/replay parity mismatches.)
  - passed rounds 1-4: no (need yes) [FAIL]
- Ledger totals: ENTRY_FEE $-100.18, EXIT_FEE $-100.11, FUNDING $0.54, REALIZED_PNL $2.14
- Stressed: 344 trades, net $-332.20, net/trade $-0.97, skipped map[filtered_spot_demand_vs_oi:140 min_notional_exceeds_risk_budget:1 stress_skipped_fill:33]
- Baseline skipped signals: map[filtered_spot_demand_vs_oi:139]

## Fixed take-profit vs trend-following exit (folds 1,2,3)

| Candidate | Fixed TP trades | Fixed TP mean ret | Trend trades | Trend mean ret | Chosen |
|---|---|---|---|---|---|
| `c1_btc_s4_squeeze` | 255 | -0.2798% | 285 | -0.2364% | trend_channel |
| `c2_btc_squeeze_flow` | 117 | -0.0585% | 118 | 0.0301% | trend_channel |

## Single-factor ablations (one at a time, folds 4,5)

| Candidate | Filter | Base trades | Base mean ret | Filtered trades | Filtered mean ret | Improves | Kept | Note |
|---|---|---|---|---|---|---|---|---|
| `c1_btc_s4_squeeze+trend_channel` | session_london_ny | 159 | 0.0537% | 135 | -0.0062% | false | false |  |
| `c1_btc_s4_squeeze+trend_channel` | funding_extremes | 159 | 0.0537% | 139 | 0.1703% | true | false |  |
| `c1_btc_s4_squeeze+trend_channel` | spot_demand_vs_oi | 159 | 0.0537% | 128 | 0.1743% | true | true |  |
| `c2_btc_squeeze_flow+trend_channel` | session_london_ny | 79 | -0.1883% | 65 | -0.1251% | true | false |  |
| `c2_btc_squeeze_flow+trend_channel` | funding_extremes | 79 | -0.1883% | 72 | -0.1090% | true | false |  |
| `c2_btc_squeeze_flow+trend_channel` | spot_demand_vs_oi | 79 | -0.1883% | 63 | -0.0701% | true | true |  |
| `c3_donchian_4h` | session_london_ny | 50 | 0.2903% | 44 | 0.2606% | false | false |  |
| `c3_donchian_4h` | funding_extremes | 50 | 0.2903% | 47 | 0.3325% | true | false |  |
| `c3_donchian_4h` | spot_demand_vs_oi | 50 | 0.2903% | 46 | 0.3632% | true | true |  |
| `c4_ema200_rsi` | session_london_ny | 179 | 0.0473% | 142 | 0.0433% | false | false |  |
| `c4_ema200_rsi` | funding_extremes | 179 | 0.0473% | 160 | 0.0610% | true | false |  |
| `c4_ema200_rsi` | spot_demand_vs_oi | 179 | 0.0473% | 113 | 0.1277% | true | true |  |

## Multiple testing

Variants tested N = **18** (cross-trial Sharpe variance 0.00272).

| Hash | Variant | Stage | Full in-sample trades | Full mean ret | Full Sharpe |
|---|---|---|---|---|---|
| e08fb765c8d78c1b | `c1_btc_s4_squeeze+fixed_tp` | A_exit | 404 | -0.1894% | -0.117 |
| bb0cc78d7fb06a49 | `c1_btc_s4_squeeze+trend_channel` | A_exit | 444 | -0.1345% | -0.074 |
| 31fd1f218241de6f | `c2_btc_squeeze_flow+fixed_tp` | A_exit | 196 | -0.1109% | -0.062 |
| 3e067b0a2bdbd345 | `c2_btc_squeeze_flow+trend_channel` | A_exit | 197 | -0.0531% | -0.026 |
| 4c081e0c3f40fdaa | `c1_btc_s4_squeeze+trend_channel+session_london_ny` | B_ablation | 369 | -0.1701% | -0.094 |
| 92102a8e74d4836d | `c1_btc_s4_squeeze+trend_channel+funding_extremes` | B_ablation | 382 | -0.0890% | -0.047 |
| 2411c3df8b297f0d | `c1_btc_s4_squeeze+trend_channel+spot_demand_vs_oi` | B_ablation | 365 | -0.1200% | -0.063 |
| bc869ba750c3e0dd | `c2_btc_squeeze_flow+trend_channel+session_london_ny` | B_ablation | 167 | -0.1005% | -0.049 |
| ee8faba7d269e6e0 | `c2_btc_squeeze_flow+trend_channel+funding_extremes` | B_ablation | 174 | 0.0090% | 0.004 |
| 3449fce75bc5f87c | `c2_btc_squeeze_flow+trend_channel+spot_demand_vs_oi` | B_ablation | 164 | -0.0495% | -0.024 |
| 07e405dc0ad16f56 | `c3_donchian_4h` | B_base | 125 | 0.0760% | 0.037 |
| 72efbd4fd055346f | `c3_donchian_4h+session_london_ny` | B_ablation | 111 | 0.0805% | 0.038 |
| bdae416d4caf27fd | `c3_donchian_4h+funding_extremes` | B_ablation | 118 | 0.1467% | 0.067 |
| f82eff15cafd08a8 | `c3_donchian_4h+spot_demand_vs_oi` | B_ablation | 119 | 0.1401% | 0.063 |
| 4aecd998f0a7d022 | `c4_ema200_rsi` | B_base | 421 | -0.0137% | -0.009 |
| 0d7449c0d784d89f | `c4_ema200_rsi+session_london_ny` | B_ablation | 324 | 0.0147% | 0.009 |
| 726fa2596b8541e1 | `c4_ema200_rsi+funding_extremes` | B_ablation | 371 | -0.0207% | -0.014 |
| bc8c892e3f97af27 | `c4_ema200_rsi+spot_demand_vs_oi` | B_ablation | 263 | 0.0075% | 0.005 |

## Research integrity

- In-sample max data time 2026-09-07T23:59:59Z < holdout start 2026-09-08T00:00:00Z: true
- Lookahead recomputation: 120 signals checked, 0 mismatches
- Holdout evaluations: 0

## Protocol

- Chronological split: in-sample first 85%, untouched holdout final 15% (day-aligned).
- In-sample research sees a truncated copy of every series (klines, mark, spot, funding, OI) ending strictly before the holdout start.
- Walk-forward: 5 chronological folds after a 31-day warm-up; folds 1-3 choose fixed-TP vs trend exit for the squeeze candidates.
- Folds 4-5 (fresh relative to exit selection) test single-factor ablations one at a time; at most one filter is kept and only if mean post-cost return per trade improves.
- Every distinct variant evaluated counts toward N for the Deflated Sharpe Ratio.
- Knockout rounds 1-4 and the $500 scorecard use in-sample walk-forward trades; ranking is by conservative expected compound growth.
- At most one challenger and one benchmark are frozen; only they are evaluated once on the untouched holdout, with no feedback into selection or parameters. A holdout failure is not replaced by the next candidate.
- If nothing survives, No trade wins and the recommendation is DO_NOT_FUND.

## Execution assumptions

- Signals use closed bars only; entries fill at the next bar's open (last price) with slippage + half-spread.
- Stops/take-profits/liquidations trigger on the MARK price candle range (live stops use workingType=MARK_PRICE); fills are market orders on last price, clamped to the last-price candle; gaps fill at the open.
- If stop and take-profit are both touched in one candle, the stop fills first.
- Isolated-margin liquidation price uses the first-bracket maintenance margin rate.
- Funding is charged from actual Binance funding events at their real timestamps (variable interval), priced at the funding-time mark price.
- Taker commission on both sides at actual fill notional; slippage/spread embedded in fill prices and reported separately.
- Quantity is rounded down to the lot step; setups whose minimum notional exceeds the risk budget or leverage cap are skipped, never rounded up.
- Thin-liquidity penalty multiplies slippage+spread when bar quote volume < 50% of its trailing 24-bar median.
- Stressed regime: 1.5x fees, 5bp slippage, 2bp half-spread, deterministic 10% skipped and 20% partial (60%) fills.

Baseline: fee 0.0500%/side, slip 1.0bp, half-spread 0.5bp. Stressed: fee 0.0750%/side, slip 5.0bp, half-spread 2.0bp, skip 10%, partial 20% @ 60%.
Instrument: BTCUSDT step 0.0010 minNotional $50 (https://www.binance.com/fapi/v1/exchangeInfo (live public filters)). Sizing: $500 start, 1.0% risk/trade, max 5x.

## Data

- funding_events: https://data.binance.vision/data/futures/um/monthly/fundingRate/BTCUSDT + https://www.binance.com/fapi/v1/fundingRate (current month)
- futures_klines_1h: https://data.binance.vision/data/futures/um/{monthly,daily}/klines/BTCUSDT/1h
- mark_price_klines_1h: https://data.binance.vision/data/futures/um/{monthly,daily}/markPriceKlines/BTCUSDT/1h
- open_interest_5m: https://data.binance.vision/data/futures/um/daily/metrics/BTCUSDT
- spot_klines_1h: https://data.binance.vision/data/spot/{monthly,daily}/klines/BTCUSDT/1h
- Bars: futures 17520, mark 17496 (missing 24), spot 17520 | funding events 2190 (mark from last-price fallback: 3) | OI points 210212 | missing archive days 0
- In-sample 2024-12-27 → 2026-09-08; walk-forward folds: #1 2025-01-27→2025-05-24 (exit_selection); #2 2025-05-24→2025-09-18 (exit_selection); #3 2025-09-18→2026-01-13 (exit_selection); #4 2026-01-13→2026-05-10 (ablation); #5 2026-05-10→2026-09-08 (ablation);
- ADL: available=false ADL quantile (/fapi/v1/adlQuantile) needs signed Demo credentials; unavailable in this run
