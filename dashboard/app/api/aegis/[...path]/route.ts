import { NextRequest, NextResponse } from "next/server";

const API_BASE =
  process.env.AEGIS_API_BASE_URL ??
  process.env.NEXT_PUBLIC_API_BASE_URL ??
  "https://staging-aegis-futures-utk2.encr.app";

function serverAdminToken(): string {
  return (process.env.AEGIS_ADMIN_TOKEN ?? "").trim();
}

async function proxy(req: NextRequest, path: string[]): Promise<NextResponse> {
  const target = `${API_BASE.replace(/\/$/, "")}/${path.join("/")}${req.nextUrl.search}`;
  const headers = new Headers();
  const contentType = req.headers.get("content-type");
  if (contentType) headers.set("Content-Type", contentType);

  const incomingAuth = req.headers.get("authorization") ?? "";
  const incomingAdmin = req.headers.get("x-aegis-admin-token") ?? "";
  const runtimeToken = incomingAdmin.trim() || incomingAuth.replace(/^Bearer\s+/i, "").trim();
  const token = runtimeToken || serverAdminToken();
  if (token) {
    headers.set("Authorization", `Bearer ${token}`);
    headers.set("X-Aegis-Admin-Token", token);
  }

  const init: RequestInit = {
    method: req.method,
    headers,
    cache: "no-store",
  };
  if (req.method !== "GET" && req.method !== "HEAD") {
    init.body = await req.text();
  }

  const upstream = await fetch(target, init);
  const body = await upstream.arrayBuffer();
  return new NextResponse(body, {
    status: upstream.status,
    headers: {
      "Content-Type": upstream.headers.get("content-type") ?? "application/json",
    },
  });
}

export async function GET(req: NextRequest, ctx: { params: Promise<{ path: string[] }> }) {
  const { path } = await ctx.params;
  return proxy(req, path);
}

export async function POST(req: NextRequest, ctx: { params: Promise<{ path: string[] }> }) {
  const { path } = await ctx.params;
  return proxy(req, path);
}
