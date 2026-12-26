import { NextRequest, NextResponse } from "next/server";
import {
  SESSION_COOKIE,
  authConfigured,
  readCookie,
  requestIsSameOrigin,
  serverAdminToken,
  sessionCookieValid,
} from "@/lib/operatorAuth";

const API_BASE =
  process.env.AEGIS_API_BASE_URL ??
  "https://staging-aegis-futures-utk2.encr.app";

function isMutation(method: string): boolean {
  return method !== "GET" && method !== "HEAD" && method !== "OPTIONS";
}

async function proxy(req: NextRequest, path: string[]): Promise<NextResponse> {
  const mutation = isMutation(req.method);
  const cookie = readCookie(req.headers.get("cookie"), SESSION_COOKIE);
  const authed = sessionCookieValid(cookie);

  if (!authConfigured() || !authed || (mutation && !requestIsSameOrigin(req))) {
    return NextResponse.json({ error: "Operator sign-in required" }, { status: 401, headers: {"Cache-Control": "no-store"} });
  }

  const target = `${API_BASE.replace(/\/$/, "")}/${path.join("/")}${req.nextUrl.search}`;
  const headers = new Headers();
  const contentType = req.headers.get("content-type");
  if (contentType) headers.set("Content-Type", contentType);

  if (authed && authConfigured()) {
    const token = serverAdminToken();
    headers.set("Authorization", `Bearer ${token}`);
    headers.set("X-Aegis-Admin-Token", token);
  }

  const init: RequestInit = {
    method: req.method,
    headers,
    cache: "no-store",
    signal: AbortSignal.timeout(12000),
  };
  if (mutation) {
    init.body = await req.text();
  }

  let upstream: Response;
  try { upstream = await fetch(target, init); } catch { return NextResponse.json({error:"Exchange service unavailable"}, {status:503}); }
  const body = await upstream.arrayBuffer();
  return new NextResponse(body, {
    status: upstream.status,
    headers: {
      "Cache-Control": "private, no-store",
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

export async function PUT(req: NextRequest, ctx: { params: Promise<{ path: string[] }> }) {
  const { path } = await ctx.params;
  return proxy(req, path);
}

export async function PATCH(req: NextRequest, ctx: { params: Promise<{ path: string[] }> }) {
  const { path } = await ctx.params;
  return proxy(req, path);
}

export async function DELETE(req: NextRequest, ctx: { params: Promise<{ path: string[] }> }) {
  const { path } = await ctx.params;
  return proxy(req, path);
}
