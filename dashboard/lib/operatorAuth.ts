import { createHmac, randomBytes, timingSafeEqual } from "crypto";

export const SESSION_COOKIE = "aegis_operator";
const SESSION_TTL_MS = 12 * 60 * 60 * 1000;

function trimEnv(name: string): string {
  return (process.env[name] ?? "").trim();
}

export function operatorPassword(): string {
  return (
    trimEnv("AEGIS_DASHBOARD_PASSWORD") ||
    trimEnv("AEGIS_OPERATOR_SECRET") ||
    trimEnv("AEGIS_ADMIN_TOKEN")
  );
}

export function sessionSecret(): string {
  return (
    trimEnv("AEGIS_OPERATOR_SECRET") ||
    trimEnv("AEGIS_DASHBOARD_PASSWORD") ||
    trimEnv("AEGIS_ADMIN_TOKEN")
  );
}

export function serverAdminToken(): string {
  return trimEnv("AEGIS_ADMIN_TOKEN");
}

export function authConfigured(): boolean {
  return operatorPassword() !== "" && sessionSecret() !== "" && serverAdminToken() !== "";
}

function safeEqual(a: string, b: string): boolean {
  const left = Buffer.from(a);
  const right = Buffer.from(b);
  if (left.length !== right.length) {
    const dummy = Buffer.alloc(left.length);
    timingSafeEqual(left, dummy);
    return false;
  }
  return timingSafeEqual(left, right);
}

export function passwordMatches(provided: string): boolean {
  const expected = operatorPassword();
  if (!expected) return false;
  return safeEqual(expected, provided.trim());
}

function sign(payload: string, secret: string): string {
  return createHmac("sha256", secret).update(payload).digest("base64url");
}

export function mintSessionCookie(): string {
  const secret = sessionSecret();
  const payload = Buffer.from(
    JSON.stringify({ exp: Date.now() + SESSION_TTL_MS, nonce: randomBytes(16).toString("hex") }),
    "utf8",
  ).toString("base64url");
  return `${payload}.${sign(payload, secret)}`;
}

export function sessionCookieValid(raw: string | undefined): boolean {
  const secret = sessionSecret();
  if (!secret || !raw) return false;
  const parts = raw.split(".");
  if (parts.length !== 2) return false;
  const [payload, mac] = parts;
  const expected = sign(payload, secret);
  if (!safeEqual(mac, expected)) return false;
  try {
    const parsed = JSON.parse(Buffer.from(payload, "base64url").toString("utf8")) as { exp?: number };
    return typeof parsed.exp === "number" && parsed.exp > Date.now();
  } catch {
    return false;
  }
}

export function requestIsSameOrigin(req: Request): boolean {
  const url = new URL(req.url);
  const origin = req.headers.get("origin");
  const referer = req.headers.get("referer");
  const host = req.headers.get("host") ?? url.host;
  const allowed = new Set([url.origin, `http://${host}`, `https://${host}`]);
  if (origin) return allowed.has(origin);
  if (referer) {
    try {
      return allowed.has(new URL(referer).origin);
    } catch {
      return false;
    }
  }
  return false;
}

export function readCookie(header: string | null, name: string): string {
  if (!header) return "";
  for (const part of header.split(";")) {
    const [k, ...rest] = part.trim().split("=");
    if (k === name) return rest.join("=");
  }
  return "";
}

export function sessionCookieHeader(value: string, maxAgeSec: number): string {
  const secure = process.env.NODE_ENV === "production" ? "; Secure" : "";
  return `${SESSION_COOKIE}=${value}; Path=/; HttpOnly; SameSite=Lax; Max-Age=${maxAgeSec}${secure}`;
}
