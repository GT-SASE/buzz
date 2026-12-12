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
 * someone who can push a branch to this repository can still get a member's
 * code. Its build can read Preview's AUTH_SECRET, seal a state naming its own
 * preview and send any member a crafted Google link; a member who has consented
 * to the app before sees no prompt, and never visits the preview.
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
 * production itself (`siteUrl`), a local dev server, this project's Vercel
 * deployments, and any exact origin listed in AUTH_PROXY_ALLOWED_ORIGINS
 * (comma separated).
 *
 * `siteUrl` is a parameter because it is NEXT_PUBLIC_SITE_URL, which Next
 * inlines only where the literal `process.env.NEXT_PUBLIC_SITE_URL` is written
 * (index.ts does); read through `env` it is undefined at runtime on Vercel.
 */
export function isAllowedProxyOrigin(
  value: string,
  siteUrl: string | undefined,
  env: Env = process.env,
) {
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
    siteUrl ?? "",
    ...(env.AUTH_PROXY_ALLOWED_ORIGINS?.split(",") ?? []),
  ].map(originOf);
  if (listed.includes(url.origin)) return true;
  return (
    url.protocol === "https:" &&
    url.port === "" &&
    vercelHost(env).test(url.hostname)
  );
}

export interface ProxyGuardOptions {
  /**
   * The secret(s) Auth.js seals states with: `config.secret` once `NextAuth`
   * has run, which fills it from AUTH_SECRET, NEXTAUTH_SECRET or
   * AUTH_SECRET_1..3. A guard that read the environment itself could hold a
   * different secret from Auth.js and then decode nothing.
   */
  secret: string | string[] | undefined;
  /** Production's origin: the literal `process.env.NEXT_PUBLIC_SITE_URL`. */
  siteUrl: string | undefined;
}

/** Why the sealed `state` may not reach Auth.js, or undefined when it may. */
async function refusal(state: string, { secret, siteUrl }: ProxyGuardOptions) {
  let origin: unknown;
  try {
    if (!secret?.length) throw new Error("no secret");
    origin = (await decode({ secret, token: state, salt: STATE_SALT }))?.origin;
  } catch {
    // Auth.js fails a state it cannot decode, so refusing it costs a
    // legitimate sign-in nothing, and the guard does not depend on reading the
    // state exactly as Auth.js does.
    return "a state it could not read";
  }
  // Auth.js forwards only for a truthy origin.
  if (!origin) return undefined;
  if (typeof origin === "string" && isAllowedProxyOrigin(origin, siteUrl)) {
    return undefined;
  }
  return `the state origin ${JSON.stringify(origin)}`;
}

/**
 * Every `state` value the request carries. Google returns it in the query; a
 * provider with response_mode form_post returns it in the body, so a POST is
 * read as well.
 */
async function requestStates(req: Request) {
  const states = new URL(req.url).searchParams.getAll("state");
  if (
    req.method === "POST" &&
    req.headers
      .get("content-type")
      ?.startsWith("application/x-www-form-urlencoded")
  ) {
    try {
      for (const value of (await req.clone().formData()).getAll("state")) {
        if (typeof value === "string") states.push(value);
      }
    } catch {
      // Not a form after all: no state in it.
    }
  }
  return states;
}

/**
 * Wraps an Auth.js route handler. A request whose state names an origin that
 * is not allowed, that cannot be read, or that is given more than once is sent
 * to the Auth.js error page and never reaches Auth.js, so no code is forwarded.
 * Several values are refused because Auth.js reads the last one
 * (`Object.fromEntries(url.searchParams)`), so a first value that looks harmless
 * must not hide a second. A request with no state, or a state with no origin
 * (an ordinary production sign-in), goes through untouched. The path is not
 * inspected: whatever route Auth.js would parse the callback from, the state is
 * checked.
 */
export function guardRedirectProxy<R extends Request>(
  handler: (req: R) => Promise<Response>,
  options: ProxyGuardOptions,
) {
  return async (req: R): Promise<Response> => {
    const states = await requestStates(req);
    // An empty state is no state to Auth.js.
    const why =
      states.length > 1
        ? "several states"
        : states[0]
          ? await refusal(states[0], options)
          : undefined;
    if (why) {
      console.warn(`[auth] redirect proxy refused ${why}`);
      return new Response(null, {
        status: 302,
        headers: { Location: ERROR_PAGE, "Cache-Control": "no-store" },
      });
    }
    return handler(req);
  };
}
