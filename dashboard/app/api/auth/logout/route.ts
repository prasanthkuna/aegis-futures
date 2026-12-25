import { NextRequest, NextResponse } from "next/server";
import { requestIsSameOrigin, sessionCookieHeader } from "@/lib/operatorAuth";

export async function POST(req: NextRequest) {
  if (!requestIsSameOrigin(req)) {
    return NextResponse.json({ error: "csrf check failed" }, { status: 401 });
  }
  const res = NextResponse.json({ ok: true });
  res.headers.set("Set-Cookie", sessionCookieHeader("", 0));
  return res;
}
