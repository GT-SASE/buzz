import {
  afterSignIn,
  safeRedirectPath,
  signInPath,
} from "~/app/portal/_lib/paths";

/** Where Auth.js keeps the address a sign-in was headed for. */
const callbackCookie = /(?:^|;\s*)(?:__Secure-)?authjs\.callback-url=([^;]*)/;

function headedFor(request: Request) {
  const value = callbackCookie.exec(request.headers.get("cookie") ?? "")?.[1];
  if (value) {
    try {
      const { pathname, search } = new URL(
        decodeURIComponent(value),
        request.url,
      );
      // The bare site is what Auth.js writes when nothing was asked for, and
      // sign-in is no place to go after signing in.
      if (pathname !== "/" && !pathname.startsWith("/portal/signin")) {
        return safeRedirectPath(pathname + search);
      }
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
export function GET(request: Request) {
  const url = new URL(signInPath(headedFor(request)), request.url);
  const error = new URL(request.url).searchParams.get("error");
  if (error) url.searchParams.set("error", error);
  return new Response(null, {
    status: 302,
    headers: { Location: url.toString(), "Cache-Control": "no-store" },
  });
}
