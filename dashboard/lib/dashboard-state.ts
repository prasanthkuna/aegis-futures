import type { BotStatus, Summary, PositionLiveData, RiskEvent, EngineHeartbeat } from "./types";
export type Result<T> = { ok: true; value: T; receivedAt: number } | { ok: false; error: string; status?: number };
export function value<T>(r?: Result<T>): T | undefined { return r?.ok ? r.value : undefined; }
export function fresh<T>(r?: Result<T>, now = Date.now(), ttl = 90000): r is Extract<Result<T>, {ok:true}> {
  return !!r?.ok && now - r.receivedAt < ttl;
}
export type TradingMode = "practice" | "demo" | "real" | "unknown";
export function tradingMode(status?: BotStatus, summary?: Summary): TradingMode {
  if (!status || !summary || typeof status.paperMode !== "boolean" || typeof status.testnet !== "boolean" || typeof summary.testnet !== "boolean" || status.testnet !== summary.testnet) return "unknown";
  if (status.paperMode === true && summary.mode === "paper") return "practice";
  if (summary.mode === "demo" && status.testnet === true && summary.testnet === true && status.paperMode === false) return "demo";
  if (status.paperMode === false && (summary.mode === "live" || summary.mode === "real") && summary.testnet === false && status.testnet === false) return "real";
  return "unknown";
}
export function positionState(pos?: Result<PositionLiveData>, now = Date.now()): "unknown" | "none" | "open" {
  if (!fresh(pos, now) || !pos.value || pos.value.verified !== true || typeof pos.value.hasPosition !== "boolean") return "unknown";
  return pos.value.hasPosition ? pos.value.position?.symbol ? "open" : "unknown" : "none";
}
export function feedState(h?: EngineHeartbeat, now = Date.now()): "unknown" | "stale" | "reported-healthy" | "unhealthy" {
  if (!h || !h.lastScanAt || !Number.isFinite(Date.parse(h.lastScanAt))) return "unknown";
  if (h.scanStalled === true || Date.parse(h.lastScanAt) > now + 5000 || now - Date.parse(h.lastScanAt) > 90000) return "stale";
  return h.marketDataHealthy === true ? "reported-healthy" : h.marketDataHealthy === false ? "unhealthy" : "unknown";
}
const UNRESOLVED = /unknown.execution|unknown.order|\bunknown\b|state.mismatch|reconcil/i;
export function unknownOrder(events?: RiskEvent[], state?: string) {
  const event = events?.find(e => e.resolved !== true && UNRESOLVED.test(`${e.type} ${e.message}`));
  return { active: !!event || /unknown|state_mismatch|reconcil/i.test(state ?? ""), event };
}
