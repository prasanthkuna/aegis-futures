import { timingSafeEqual } from "node:crypto";
import { NextRequest, NextResponse } from "next/server";

const reads = new Set(["status", "dashboard/summary", "signals", "signals/session", "signals/feed", "position/live", "analytics/playbooks", "trades/closed", "dashboard/strategy-truth", "risk-events", "config/current"]);
const writes = new Set(["bot/start", "bot/pause", "bot/kill", "execute", "config/update"]);
const fail = (status: number, message: string) => NextResponse.json({ message }, { status, headers: { "Cache-Control": "no-store" } });

async function proxy(req: NextRequest, path: string[]): Promise<NextResponse> {
  const name = path.join("/");
  const isRead = req.method === "GET";
  if (!(isRead ? reads : writes).has(name)) return fail(404, "This dashboard action is unavailable.");
  const expected = (process.env.AEGIS_ADMIN_TOKEN ?? "").trim();
  if (!expected) return fail(503, "Dashboard access is not configured.");
  const supplied = (req.headers.get("x-aegis-admin-token") ?? req.headers.get("authorization")?.replace(/^Bearer\s+/i, "") ?? "").trim();
  const a = Buffer.from(expected), b = Buffer.from(supplied);
  if (!b.length || a.length !== b.length || !timingSafeEqual(a, b)) return fail(401, "Enter your dashboard access token.");
  const base = (process.env.AEGIS_API_BASE_URL ?? "").replace(/\/$/, "");
  if (!base) return fail(503, "Dashboard server address is not configured.");
  const headers = new Headers({ Authorization: `Bearer ${expected}`, "X-Aegis-Admin-Token": expected, "Content-Type": "application/json" });
  try {
    // The dashboard never starts or executes a real-money strategy. Require a fresh
    // verified, isolated practice status for actions other than pausing new trades.
    if (!isRead && name !== "bot/pause") {
      const check = await fetch(`${base}/status`, { headers, cache: "no-store", signal: AbortSignal.timeout(8000) });
      if (!check.ok) return fail(409, "Cannot confirm practice mode. No action was sent.");
      const status = await check.json();
      if (status.paperMode !== true || status.liveExecutionWired !== false) return fail(409, "This action is only available in isolated practice mode.");
    }
    const upstream = await fetch(`${base}/${name}${isRead ? req.nextUrl.search : ""}`, {
      method: req.method, headers, cache: "no-store", body: isRead ? undefined : await req.text(), signal: AbortSignal.timeout(12000),
    });
    return new NextResponse(await upstream.arrayBuffer(), { status: upstream.status, headers: { "Content-Type": upstream.headers.get("content-type") ?? "application/json", "Cache-Control": "no-store" } });
  } catch {
    return fail(502, isRead ? "Unable to reach Aegis. Please try again." : "Cannot confirm the action result. Check status before trying again.");
  }
}
export async function GET(req: NextRequest, ctx: {params: Promise<{path: string[]}>}) { return proxy(req, (await ctx.params).path); }
export async function POST(req: NextRequest, ctx: {params: Promise<{path: string[]}>}) { return proxy(req, (await ctx.params).path); }
