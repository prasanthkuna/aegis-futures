# Aegis plain-language dashboard

The browser only talks to this Next.js app. All Aegis API calls go through the server-side `/api/aegis/*` proxy, which adds the admin token on the server. Configure these **server-only** variables in the deployment environment (never with a `NEXT_PUBLIC_` prefix):

- `AEGIS_API_BASE_URL` — Aegis Encore API base URL (defaults to staging).
- `AEGIS_ADMIN_TOKEN` — backend admin token. Never sent to the browser.
- `AEGIS_DASHBOARD_PASSWORD` — operator sign-in password (falls back to `AEGIS_OPERATOR_SECRET`, then `AEGIS_ADMIN_TOKEN`).
- `AEGIS_OPERATOR_SECRET` — HMAC secret for the operator session cookie.

The dashboard requires the existing operator password to view account data. `POST /api/auth/login` sets a signed `HttpOnly` cookie, `POST /api/auth/logout` clears it, and every proxy call must present that session. Mutations must also be same-origin. Browser-supplied tokens are ignored. Keep `AEGIS_DASHBOARD_PASSWORD` unchanged; set `AEGIS_ADMIN_TOKEN` to the same value as Encore `AegisAdminToken`.

Practice, Binance Demo, real-money and unconfirmed modes are shown separately, and every order-sending confirmation states which one is active. Liquidation price, client order IDs and similar fields show "Not available" when the backend does not supply them; no estimate is fabricated. Unresolved UNKNOWN orders, state mismatches and closes still being reconciled are shown as a blocking warning.

## Verification

`pnpm install --frozen-lockfile`, `npx tsc --noEmit` and `pnpm build`. The proxy and operator-auth flow are covered end to end by `integration/dashboard_proxy_test.go` (`go test -tags integration ./integration`).
