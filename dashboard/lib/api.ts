export async function operatorSession(): Promise<boolean> {
  try {
    const res = await fetch("/api/auth/session", { cache: "no-store", credentials: "same-origin" });
    if (!res.ok) return false;
    const body = (await res.json()) as { authenticated?: boolean };
    return !!body.authenticated;
  } catch {
    return false;
  }
}

export async function loginOperator(password: string): Promise<void> {
  const res = await fetch("/api/auth/login", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    credentials: "same-origin",
    body: JSON.stringify({ password }),
  });
  if (!res.ok) {
    let detail = `login ${res.status}`;
    try {
      const body = (await res.json()) as { error?: string };
      if (body?.error) detail = body.error;
    } catch {
      /* keep status text */
    }
    throw new Error(detail);
  }
}

export async function logoutOperator(): Promise<void> {
  await fetch("/api/auth/logout", {
    method: "POST",
    credentials: "same-origin",
  });
}

export class ApiError extends Error {
  constructor(message: string, public readonly status: number) {
    super(message);
  }
}

export async function api<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`/api/aegis${path}`, {
    ...init,
    credentials: "same-origin",
    headers: {
      "Content-Type": "application/json",
      ...init?.headers,
    },
    cache: "no-store",
    signal: init?.signal ?? AbortSignal.timeout(15000),
  });
  if (!res.ok) {
    let detail = `Request failed (${res.status})`;
    try {
      const body = (await res.json()) as { message?: string; error?: string };
      if (body?.message) detail = body.message;
      else if (body?.error) detail = body.error;
    } catch {
      /* keep status text */
    }
    throw new ApiError(detail, res.status);
  }
  return res.json() as Promise<T>;
}
