import { NextResponse, type NextRequest } from "next/server";

import {
  afterSignIn,
  safeRedirectPath,
  signInPath,
} from "~/app/portal/_lib/paths";

/** Where Auth.js keeps the address a sign-in was headed for. */
const callbackCookies = [
  "__Secure-authjs.callback-url",
  "authjs.callback-url",
] as const;

function headedFor(request: NextRequest) {
  for (const name of callbackCookies) {
    const value = request.cookies.get(name)?.value;
    if (!value) continue;
    try {
      const { pathname, search } = new URL(value, request.url);
      // The bare site is what Auth.js writes when nothing was asked for, and
      // sign-in is no place to go after signing in.
      if (pathname === "/" || pathname.startsWith("/portal/signin")) break;
      return safeRedirectPath(pathname + search);
    } catch {
      // Not an address: the usual landing.
    }
  }
  return afterSignIn;
}

/**
 * A sign-in that did not finish (cancelled at Google, too slow, refused) comes
 * here from Auth.js. Back to the sign-in card, keeping the check-in code or the
 * event the visitor came with.
 */
export function GET(request: NextRequest) {
  const url = new URL(signInPath(headedFor(request)), request.url);
  const error = request.nextUrl.searchParams.get("error");
  if (error) url.searchParams.set("error", error);
  const response = NextResponse.redirect(url);
  response.headers.set("Cache-Control", "no-store");
  return response;
}
