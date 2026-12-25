# Aegis plain-language dashboard

This dashboard uses authenticated access to a separate Aegis API. Set the **server-only** `AEGIS_API_BASE_URL` and `AEGIS_ADMIN_TOKEN` in the deployment environment. They are required; the proxy rejects requests if access is not configured. Enter the same dashboard access token in the private unlock screen. It is held in the current tab's memory and not embedded in the JavaScript bundle or stored persistently. This only secures the dashboard proxy; protect the underlying backend independently.

Practice, demo, real-money, and unconfirmed modes are shown separately. The proxy only allows order-start/execute/kill/config actions in verified isolated practice mode. Pause is allowed for authorized operators; pausing does not close real positions. Real orders must be submitted by the user at the exchange. Liquidation price, client order IDs, and risk status are unavailable when not supplied by the backend. No estimate is fabricated.

The initial goal display is a research target, not a forecast. Cumulative and weekly net results are distinct; paper fills and funding are not equivalent to real execution.

## Verification

`pnpm exec tsc --noEmit`, `pnpm test:state`, `pnpm test:ui` and `pnpm build`.
The state tests need Node 22+ type stripping (or Node 24). See [UI tests](tests/README.md) for the local mocked-browser tests. No actual exchange order is sent.
