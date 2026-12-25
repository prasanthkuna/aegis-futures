const KEY = "aegisAdminToken";
let memoryToken = "";
export function getAdminToken(): string {
  if (typeof window === "undefined") return "";
  return memoryToken;
}
export function setAdminToken(token: string) {
  memoryToken = token.trim();
  if (typeof window !== "undefined") {
    // Remove the credential previously persisted by the legacy dashboard.
    try { window.localStorage.removeItem(KEY); window.sessionStorage.removeItem(KEY); } catch { /* storage can be unavailable */ }
  }
}
export class ApiError extends Error {
  constructor(message: string, public readonly status: number) { super(message); }
}
export async function api<T>(path: string, init?: RequestInit): Promise<T> {
  const headers = new Headers(init?.headers);
  const token = getAdminToken();
  if (token) headers.set("Authorization", `Bearer ${token}`);
  headers.set("Content-Type", "application/json");
  const res = await fetch(`/api/aegis${path}`, { ...init, headers, cache: "no-store", signal: init?.signal ?? AbortSignal.timeout(15000) });
  if (!res.ok) {
    let detail = `Request failed (${res.status})`;
    try { const body = await res.json(); detail = body.message || body.error || detail; } catch { /* do not display raw HTML */ }
    throw new ApiError(detail, res.status);
  }
  return res.json();
}
