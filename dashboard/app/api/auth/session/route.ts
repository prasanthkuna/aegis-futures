import { NextRequest, NextResponse } from "next/server";
import { SESSION_COOKIE, authConfigured, readCookie, sessionCookieValid } from "@/lib/operatorAuth";

export async function GET(req: NextRequest) {
  if (!authConfigured()) {
    return NextResponse.json({ authenticated: false, configured: false }, { status: 401 });
  }
  const cookie = readCookie(req.headers.get("cookie"), SESSION_COOKIE);
  return NextResponse.json({ authenticated: sessionCookieValid(cookie), configured: true });
}
