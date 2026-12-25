const base =
  process.env.NEXT_PUBLIC_API_BASE_URL ??
  "https://staging-aegis-futures-utk2.encr.app";

const TOKEN_KEY = "aegisAdminToken";

export function getAdminToken(): string {
  if (typeof window !== "undefined") {
    const local = window.localStorage.getItem(TOKEN_KEY);
    if (local && local.trim()) return local.trim();
  }
  return (process.env.NEXT_PUBLIC_AEGIS_ADMIN_TOKEN ?? "").trim();
}

export function setAdminToken(token: string): void {
  if (typeof window === "undefined") return;
  const v = token.trim();
  if (!v) {
    window.localStorage.removeItem(TOKEN_KEY);
    return;
  }
  window.localStorage.setItem(TOKEN_KEY, v);
}

function authHeaders(): Record<string, string> {
  const token = getAdminToken();
  if (!token) return {};
  return {
    Authorization: `Bearer ${token}`,
    "X-Aegis-Admin-Token": token,
  };
}

export async function api<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`${base}${path}`, {
    ...init,
    headers: {
      "Content-Type": "application/json",
      ...authHeaders(),
      ...init?.headers,
    },
    cache: "no-store",
  });
  if (!res.ok) {
    let detail = `${path} ${res.status}`;
    try {
      const body = (await res.json()) as { message?: string; error?: string };
      if (body?.message) detail = body.message;
      else if (body?.error) detail = body.error;
    } catch {
      /* keep status text */
    }
    throw new Error(detail);
  }
  return res.json() as Promise<T>;
}
