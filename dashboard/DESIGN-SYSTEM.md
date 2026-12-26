# Aegis workstation

Design direction: a restrained, readable financial workstation. The shared tokens in `app/tokens.css` own colour, spacing, type, radius and minimum target sizes; `app/globals.css` owns layout and component styling. The words live in `lib/wording.ts`. Do not communicate account environment, loss or protection by colour alone.

## Data contracts and safety

- Private reads and mutations require a valid operator session at the Next proxy, and protected backend reads require the server-side admin token. Configure both operator authentication and matching Encore admin token before release. No browser-visible tokens.
- A flat position is only rendered when `verified=true`; unknown and inconsistent results are distinct from flat.
- Wallet equity and exchange income have explicit verification flags. A partial or malformed response is not a confirmed zero.
- Older exchange trade rows have only mode=live, not immutable account identity. The dashboard labels these as legacy unscoped records and withholds account-specific ledger and same-period reconciliation claims. **Mainnet start remains gated.** Before enabling those metrics, migrate to immutable account/environment identity on orders, positions, fills and ledger rows; backfill only provable attribution. Compare identical currency, period, gross/net and fees/funding, including pagination. Do not label existing rows by current account configuration.
- A confirmed exchange position is not proof that its stop exists. Position protection is shown only when matching orders are returned by the exchange.
- Settings changes are transactionally committed with audit record; after save, read back the effective values. Demo override differs from configured cap.
- Independent polling: fast engine/position status, slower configuration/research, no polling irrelevant route data. Every request has its own timeout.
- Historical backtests are research, not a funding recommendation. No auto-enabling live trades.

## Verification

`node --test tests/dashboard-state.test.mjs` (Node 22+ TypeScript stripping).
The fixture browser audit in `tests/dashboard-browser.cjs` intercepts all dashboard API requests and rejects mutations. Run with Playwright installed against a locally started dashboard; optionally set TEST_BASE_URL and PLAYWRIGHT_CHROMIUM_EXECUTABLE. It checks seven routes at 320, 390, 768 and 1440 CSS pixels, unknown position and sign-out. Screenshots use synthetic data.

Before production: independently verify authenticated backend reads, current Encore API schema, Demo order lifecycle, persisted account identity, loss/fee/funding accounting, reconciliation, immutable historical cohorts, full history pagination, radar data freshness, alert durability and signed exchange protection. Frontend tests do not prove live order or monetary correctness.
