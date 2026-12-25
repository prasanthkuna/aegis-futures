import type { BotStatus, Summary, PositionLiveData, RiskEvent, EngineHeartbeat } from "./types";
export type Result<T> = { ok: true; value: T; receivedAt: number } | { ok: false; error: string };
export function value<T>(r?: Result<T>): T | undefined { return r?.ok ? r.value : undefined; }
export function fresh<T>(r?: Result<T>, now = Date.now(), ttl = 90000): r is Extract<Result<T>, {ok:true}> {
  return !!r?.ok && now - r.receivedAt < ttl;
}
export type TradingMode = "practice" | "demo" | "real" | "unknown";
export function tradingMode(status?: BotStatus, summary?: Summary): TradingMode {
  if (!status || !summary) return "unknown";
  if (status.paperMode === true && summary.mode === "paper") return "practice";
  if (status.paperMode === false && summary.mode === "live") return summary.testnet === true ? "demo" : summary.testnet === false ? "real" : "unknown";
  return "unknown";
}
export function canPractice(status?: BotStatus, summary?: Summary): boolean {
  return tradingMode(status, summary) === "practice" && status?.liveExecutionWired === false;
}
export function positionState(pos?: Result<PositionLiveData>, now = Date.now()): "unknown" | "none" | "open" {
  if (!fresh(pos, now) || !pos.value || typeof pos.value.hasPosition !== "boolean") return "unknown";
  return pos.value.hasPosition ? pos.value.position?.symbol ? "open" : "unknown" : "none";
}
export function feedState(h?: EngineHeartbeat, now = Date.now()): "unknown" | "stale" | "reported-healthy" | "unhealthy" {
  if (!h || !h.lastScanAt || !Number.isFinite(Date.parse(h.lastScanAt))) return "unknown";
  if (now - Date.parse(h.lastScanAt) > 90000) return "stale";
  return h.marketDataHealthy === true ? "reported-healthy" : h.marketDataHealthy === false ? "unhealthy" : "unknown";
}
export function unknownOrder(events?: RiskEvent[], state?: string) {
  const event = events?.find(e => e.resolved !== true && /unknown.execution|unknown.order|\bunknown\b|state.mismatch/i.test(`${e.type} ${e.message}`));
  return { active: !!event || /unknown|state_mismatch/i.test(state ?? ""), event };
}
