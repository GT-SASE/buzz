import {
  afterSignIn,
  safeRedirectPath,
  signInPath,
} from "~/app/portal/_lib/paths";

/**
 * Where Auth.js keeps the address a sign-in was headed for: the first name over
 * https, the second in development.
 */
const callbackCookies = ["__Secure-authjs.callback-url", "authjs.callback-url"];

function headedFor(request: Request) {
  const cookies = (request.headers.get("cookie") ?? "").split(/;\s*/);
  for (const name of callbackCookies) {
    const value = cookies.find((cookie) => cookie.startsWith(`${name}=`));
    if (!value) continue;
    try {
      const { pathname, search } = new URL(
        decodeURIComponent(value.slice(name.length + 1)),
        request.url,
      );
      // The bare site is what Auth.js writes when nothing was asked for, and
      // sign-in is no place to go after signing in.
      if (pathname !== "/" && !pathname.startsWith("/portal/signin")) {
        return safeRedirectPath(pathname + search);
      }
    } catch {
      // Not an address: try the next.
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
