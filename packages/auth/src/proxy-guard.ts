import { decode } from "@auth/core/jwt";

/**
 * Production is the Google redirect proxy for previews and localhost
 * (AUTH_REDIRECT_PROXY_URL, index.ts). Google returns every code to the one
 * registered callback; Auth.js then reads `origin` out of the sealed `state`
 * and answers 302 to `<origin>?code=...&state=...`, with no check on where that
 * is (@auth/core lib/actions/callback/index.js). A state naming an attacker's
 * origin therefore hands the attacker the victim's code, and anyone who can seal
 * one (a holder of AUTH_SECRET, or a request that makes production derive its
 * own origin from a forged X-Forwarded-Host) can build it. This guard sits in
 * front of the handlers and refuses a state whose origin is not one of ours,
 * before Auth.js can forward anything.
 *
 * Residual, accepted: a preview of a branch is an allowed origin by design, so
 * someone who can push a branch to this repository can still receive the code
 * of a member they lure to a sign-in that names that preview.
 */

/** The salt Auth.js seals the state with (lib/actions/callback/oauth/checks.js). */
const STATE_SALT = "encodedState";

/**
 * The Vercel project and team behind this site. Vercel names every deployment
 * `<project>-<hash>-<team>.vercel.app` and every branch
 * `<project>-git-<branch>-<team>.vercel.app`
 * (https://vercel.com/docs/deployments/generated-urls). It exposes the project's
 * name to a deployment as VERCEL_PROJECT_NAME and the team's slug nowhere.
 */
const DEFAULT_VERCEL_PROJECT = "buzz";
const VERCEL_TEAM = "sasegt";

const ERROR_PAGE = "/api/auth/error?error=AccessDenied";

type Env = Record<string, string | undefined>;

function escapeRegExp(text: string) {
  return text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

/** The origin of an http(s) URL, or undefined for anything else. */
function originOf(value: string) {
  try {
    const url = new URL(value.trim());
    return url.protocol === "https:" || url.protocol === "http:"
      ? url.origin
      : undefined;
  } catch {
    return undefined;
  }
}

/**
 * Hosts Vercel gives this project's deployments, anchored at both ends. The
 * hash is nine lowercase letters and digits and a branch is a DNS label, so
 * `buzz-x-sasegt.vercel.app.evil.example` and `evilbuzz-...` do not match.
 */
function vercelHost(env: Env) {
  const named = env.VERCEL_PROJECT_NAME?.trim();
  const project = escapeRegExp(
    named === undefined || named === "" ? DEFAULT_VERCEL_PROJECT : named,
  );
  return new RegExp(
    `^${project}-(?:[a-z0-9]{9}|git-[a-z0-9-]+)-${VERCEL_TEAM}\\.vercel\\.app$`,
  );
}

/**
 * Whether the proxy may send a code to `value`, the `origin` a state carries
 * (in practice the preview's whole callback URL; only its origin counts):
 * production itself, a local dev server, this project's Vercel deployments, and
 * any exact origin listed in AUTH_PROXY_ALLOWED_ORIGINS (comma separated).
 */
export function isAllowedProxyOrigin(value: string, env: Env = process.env) {
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    return false;
  }
  // A code sent to the member's own machine reaches nobody else.
  if (
    url.protocol === "http:" &&
    (url.hostname === "localhost" || url.hostname === "127.0.0.1")
  ) {
    return true;
  }
  const listed = [
    env.NEXT_PUBLIC_SITE_URL ?? "",
    ...(env.AUTH_PROXY_ALLOWED_ORIGINS?.split(",") ?? []),
  ].map(originOf);
  if (listed.includes(url.origin)) return true;
  return (
    url.protocol === "https:" &&
    url.port === "" &&
    vercelHost(env).test(url.hostname)
  );
}

/** The `origin` of a sealed state, or undefined when it carries none or will not decode. */
async function stateOrigin(state: string): Promise<unknown> {
  const secret = process.env.AUTH_SECRET ?? process.env.NEXTAUTH_SECRET;
  if (!secret) return undefined;
  try {
    const payload = await decode({ secret, token: state, salt: STATE_SALT });
    return payload?.origin;
  } catch {
    // Auth.js rejects a state it cannot decode, as it always has.
    return undefined;
  }
}

/**
 * Google returns the state in the query. A provider with response_mode
 * form_post returns it in the body, so a POST is read as well.
 */
async function requestState(req: Request) {
  const fromQuery = new URL(req.url).searchParams.get("state");
  if (fromQuery) return fromQuery;
  if (
    req.method !== "POST" ||
    !req.headers
      .get("content-type")
      ?.startsWith("application/x-www-form-urlencoded")
  ) {
    return null;
  }
  try {
    const fromBody = (await req.clone().formData()).get("state");
    return typeof fromBody === "string" ? fromBody : null;
  } catch {
    return null;
  }
}

/**
 * Wraps an Auth.js route handler. A request whose state names an origin that
 * is not allowed is sent to the Auth.js error page and never reaches Auth.js,
 * so no code is forwarded. Every other request, a state with no origin (an
 * ordinary production sign-in) or one that does not decode included, goes
 * through untouched. The path is not inspected: whatever route Auth.js would
 * parse the callback from, the state is checked.
 */
export function guardRedirectProxy<R extends Request>(
  handler: (req: R) => Promise<Response>,
) {
  return async (req: R): Promise<Response> => {
    const state = await requestState(req);
    if (state) {
      const origin = await stateOrigin(state);
      // Auth.js forwards only for a truthy origin.
      if (
        origin &&
        (typeof origin !== "string" || !isAllowedProxyOrigin(origin))
      ) {
        console.warn(
          `[auth] redirect proxy refused state origin ${JSON.stringify(origin)}`,
        );
        return new Response(null, {
          status: 302,
          headers: { Location: ERROR_PAGE, "Cache-Control": "no-store" },
        });
      }
    }
    return handler(req);
  };
}
