import { NextRequest, NextResponse } from "next/server";
import {
  authConfigured,
  mintSessionCookie,
  passwordMatches,
  requestIsSameOrigin,
  sessionCookieHeader,
} from "@/lib/operatorAuth";

export async function POST(req: NextRequest) {
  if (!authConfigured()) {
    return NextResponse.json({ error: "operator auth misconfigured" }, { status: 401 });
  }
  if (!requestIsSameOrigin(req)) {
    return NextResponse.json({ error: "csrf check failed" }, { status: 401 });
  }
  let password = "";
  const contentType = req.headers.get("content-type") ?? "";
  if (contentType.includes("application/json")) {
    const body = (await req.json()) as { password?: string };
    password = body.password ?? "";
  } else {
    const form = await req.formData();
    password = String(form.get("password") ?? "");
  }
  if (!passwordMatches(password)) {
    return NextResponse.json({ error: "invalid operator credentials" }, { status: 401 });
  }
  const res = NextResponse.json({ ok: true });
  res.headers.set("Set-Cookie", sessionCookieHeader(mintSessionCookie(), 12 * 60 * 60));
  return res;
}
