import { decode } from "@auth/core/jwt";

import { SIGN_IN_FAILED } from "./sign-in-failed";

/**
 * Production is the Google redirect proxy for localhost and for any origin
 * listed in AUTH_PROXY_ALLOWED_ORIGINS (AUTH_REDIRECT_PROXY_URL, index.ts).
 * Google returns every code to the one registered callback; Auth.js then reads
 * `origin` out of the sealed `state` and answers 302 to the raw string
 * `<origin>?code=...&state=...`, with no check on where that is (@auth/core
 * lib/actions/callback/index.js). A state naming an attacker's origin therefore
 * hands the attacker the victim's code, and anyone who can seal one (a holder
 * of AUTH_SECRET, or a request that makes production derive its own origin from
 * a forged X-Forwarded-Host) can build it. This guard sits in front of the
 * handlers and refuses a state whose origin is not one of ours, before Auth.js
 * can forward anything.
 *
 * The whole string is checked, not only its origin: Auth.js appends the code to
 * it as is, so a path, query or userinfo on an allowed origin (an open redirect
 * there, `blob:https://<allowed>/...`) would carry the code elsewhere. What a
 * sender really puts there is its own callback URL, `provider.callbackUrl`
 * (lib/utils/providers.js): its origin plus `<basePath>/callback/<id>`, so that
 * is the only form allowed.
 *
 * No Vercel host is allowed on its own. A pattern over a team's deployment
 * hosts cannot tell this project's apart from another project's on the same
 * team (any project named `buzz-git-...` gets hosts of the same shape), so an
 * origin is allowed only when it is production, a local dev server or listed
 * exactly in AUTH_PROXY_ALLOWED_ORIGINS. A preview signs in through production
 * only if the owner lists it and it seals states with production's AUTH_SECRET,
 * since production refuses a state it cannot decode.
 */

/** The salt Auth.js seals the state with (lib/actions/callback/oauth/checks.js). */
const STATE_SALT = "encodedState";

const ERROR_PAGE = `${SIGN_IN_FAILED}?error=OAuthCallbackError`;

type Env = Record<string, string | undefined>;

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
  /**
   * The path of the Google callback, `<basePath>/callback/google`, with the
   * `basePath` Auth.js ended up with (`config.basePath` once `NextAuth` has
   * run). A sender's `origin` is its own origin plus this path, nothing else.
   */
  callbackPath: string;
}

/**
 * Whether the proxy may send a code to `value`, the `origin` a state carries.
 * It must be exactly `<origin><callbackPath>` (no query, hash, userinfo or
 * other path, which also rules out `blob:` and `javascript:`) where `<origin>`
 * is production itself (`siteUrl`), a local dev server, or any origin listed in
 * AUTH_PROXY_ALLOWED_ORIGINS (comma separated; each entry is read as an origin,
 * so case, `:443` and a trailing slash do not matter).
 *
 * `siteUrl` is a parameter because it is NEXT_PUBLIC_SITE_URL, which Next
 * inlines only where the literal `process.env.NEXT_PUBLIC_SITE_URL` is written
 * (index.ts does); read through `env` it is undefined at runtime on Vercel.
 */
export function isAllowedProxyOrigin(
  value: string,
  {
    siteUrl,
    callbackPath,
  }: Pick<ProxyGuardOptions, "siteUrl" | "callbackPath">,
  env: Env = process.env,
) {
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    return false;
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") return false;
  // Auth.js sends the code to this very string, so only the URL a sender
  // itself writes passes. The string must also equal what the parser read: a
  // bare `?` or `#`, a tab or userinfo leaves `url.origin` looking right.
  if (value !== `${url.origin}${callbackPath}`) return false;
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
  return listed.includes(url.origin);
}

/** Why the sealed `state` may not reach Auth.js, or undefined when it may. */
async function refusal(state: string, options: ProxyGuardOptions) {
  const { secret } = options;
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
  if (typeof origin === "string" && isAllowedProxyOrigin(origin, options)) {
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
 * back to sign-in and never reaches Auth.js, so no code is forwarded.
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
