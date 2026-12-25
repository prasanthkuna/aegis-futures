# Dashboard UI verification

Run `pnpm install`, `pnpm exec playwright install chromium`, then `pnpm test:ui`. Set `CHROMIUM_PATH` to use an installed Chromium. Optional `AEGIS_SCREENSHOT_DIR` saves desktop and mobile PNGs.

The test starts a loopback fixture API and Next dev server, uses a dummy access token, and never calls Binance or a deployed API. It verifies the privilege proxy, display semantics, missing/error and unsafe order states, and a mobile viewport. The test does not validate actual exchange fills or backend safety.
