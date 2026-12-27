/**
 * Production is the Google redirect proxy: Auth.js forwards the code to the
 * `origin` inside the sealed state, whatever it is. The guard in front of the
 * handlers refuses any origin that is not production, localhost or listed
 * exactly in AUTH_PROXY_ALLOWED_ORIGINS, and any value that is not that
 * origin's own Google callback URL, because Auth.js appends the code to the
 * string as it is. States here are sealed with Auth.js's own `encode`, as a holder of AUTH_SECRET would, and the control cases run the
 * real Auth.js callback so the refusals cannot pass by an unreadable state.
 */
import { Auth } from "@auth/core";
import { encode } from "@auth/core/jwt";
import Google from "@auth/core/providers/google";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  mock,
  spyOn,
} from "bun:test";

import {
  guardRedirectProxy,
  isAllowedProxyOrigin,
} from "../../packages/auth/src/proxy-guard";
import { stubEnv, unstubAllEnvs } from "../helpers/env";

const SECRET = "s".repeat(40);
const PRODUCTION = "https://buzz.example";
const CODE = "4/0AVictimCode";
const ERROR_PAGE = "/portal/signin/failed?error=OAuthCallbackError";

const CALLBACK_PATH = "/api/auth/callback/google";
const callback = (origin: string) => `${origin}${CALLBACK_PATH}`;

/** A state as Auth.js seals it: salt `encodedState`, payload `{ origin, random }`. */
function seal(origin: unknown, { secret = SECRET } = {}) {
  return encode({
    secret,
    salt: "encodedState",
    token: { origin, random: "r" },
    maxAge: 60 * 15,
  });
}

/** The request Google's redirect makes to production's callback. */
const callbackRequest = (state: string, path = "/api/auth/callback/google") =>
  new Request(
    `${PRODUCTION}${path}?${new URLSearchParams({ code: CODE, state })}`,
  );

let innerCalls: Request[] = [];
const inner = async (req: Request) => {
  innerCalls.push(req);
  return new Response("inner");
};
const options = {
  secret: SECRET,
  siteUrl: PRODUCTION,
  callbackPath: CALLBACK_PATH,
};
const guarded = guardRedirectProxy(inner, options);

function expectRefused(res: Response) {
  expect(res.status).toBe(302);
  expect(res.headers.get("Location")).toBe(ERROR_PAGE);
  expect(JSON.stringify([...res.headers])).not.toContain(CODE);
  expect(innerCalls).toHaveLength(0);
}

beforeEach(() => {
  innerCalls = [];
  stubEnv("AUTH_PROXY_ALLOWED_ORIGINS", "");
  spyOn(console, "warn").mockImplementation(() => undefined);
});

afterEach(() => {
  unstubAllEnvs();
  mock.restore();
});

describe("guardRedirectProxy refuses a state whose origin is not ours", () => {
  const refused = [
    ["a foreign origin", callback("https://attacker.example")],
    [
      "a look-alike suffix on a deployment host",
      callback("https://buzz-abc123def-sasegt.vercel.app.attacker.example"),
    ],
    [
      "a look-alike prefix on a deployment host",
      callback("https://evilbuzz-abc123def-sasegt.vercel.app"),
    ],
    [
      "another team's deployment",
      callback("https://buzz-abc123def-attacker.vercel.app"),
    ],
    [
      "another project's deployment",
      callback("https://other-abc123def-sasegt.vercel.app"),
    ],
    [
      "a hash of the wrong length",
      callback("https://buzz-abc-sasegt.vercel.app"),
    ],
    [
      "a deployment URL of the team",
      callback("https://buzz-abc123def-sasegt.vercel.app"),
    ],
    [
      "a branch URL of the team",
      callback("https://buzz-git-feat-x-sasegt.vercel.app"),
    ],
    [
      "a branch URL another project of the team could own",
      callback("https://buzz-git-evil-sasegt.vercel.app"),
    ],
    [
      "a deployment host on another port",
      callback("https://buzz-abc123def-sasegt.vercel.app:8443"),
    ],
    [
      "an http deployment host",
      callback("http://buzz-abc123def-sasegt.vercel.app"),
    ],
    ["an http production origin", callback("http://buzz.example")],
    [
      "a look-alike of production",
      callback("https://buzz.example.attacker.example"),
    ],
    [
      "a look-alike localhost",
      callback("http://localhost.attacker.example:3000"),
    ],
    ["a look-alike 127.0.0.1", callback("http://127.0.0.1.attacker.example")],
    ["https localhost", callback("https://localhost:3000")],
    ["a non-http scheme", "javascript:alert(1)"],
    [
      "an allowed origin with another path",
      `${PRODUCTION}/api/auth/callback/other`,
    ],
    [
      "an allowed origin with a path that goes on",
      `${callback(PRODUCTION)}/more`,
    ],
    ["an allowed origin with a trailing slash", `${callback(PRODUCTION)}/`],
    ["an allowed origin with no path", "http://localhost:3000"],
    [
      "an open redirect on localhost",
      "http://localhost:8080/redirect?url=https://attacker.example/c",
    ],
    [
      "the callback with a query added",
      `${callback("http://localhost:3000")}?next=https://attacker.example`,
    ],
    ["the callback with an empty query", `${callback(PRODUCTION)}?`],
    ["the callback with a hash added", `${callback(PRODUCTION)}#x`],
    ["the callback with an empty hash", `${callback(PRODUCTION)}#`],
    ["a blob URL of an allowed origin", `blob:${callback(PRODUCTION)}`],
    [
      "userinfo that makes another host look like localhost",
      "http://localhost@attacker.example/api/auth/callback/google",
    ],
    [
      "userinfo on an allowed origin",
      "http://user:pass@localhost:3000/api/auth/callback/google",
    ],
    ["whitespace around the callback", ` ${callback(PRODUCTION)} `],
    ["text that is not a URL", "not a url"],
    ["an origin that is not text", { href: PRODUCTION }],
  ] as const;

  for (const [name, origin] of refused) {
    it(name, async () => {
      expectRefused(await guarded(callbackRequest(await seal(origin))));
    });
  }

  it("whatever path the request has", async () => {
    const state = await seal(callback("https://attacker.example"));
    expectRefused(
      await guarded(callbackRequest(state, "/api/auth//callback/google/")),
    );
  });

  it("when the state arrives in a form body", async () => {
    const state = await seal(callback("https://attacker.example"));
    const res = await guarded(
      new Request(`${PRODUCTION}/api/auth/callback/google`, {
        method: "POST",
        headers: { "content-type": "application/x-www-form-urlencoded" },
        body: new URLSearchParams({ code: CODE, state }),
      }),
    );
    expectRefused(res);
  });
});

describe("guardRedirectProxy lets an allowed origin through to Auth.js", () => {
  const allowed = [
    ["production", callback(PRODUCTION)],
    ["localhost on any port", callback("http://localhost:3000")],
    ["localhost with no port", callback("http://localhost")],
    ["127.0.0.1 on any port", callback("http://127.0.0.1:4173")],
  ] as const;

  for (const [name, origin] of allowed) {
    it(name, async () => {
      const req = callbackRequest(await seal(origin));
      const res = await guarded(req);
      expect(await res.text()).toBe("inner");
      expect(innerCalls).toEqual([req]);
    });
  }

  it("an origin named in AUTH_PROXY_ALLOWED_ORIGINS, and only that origin", async () => {
    stubEnv(
      "AUTH_PROXY_ALLOWED_ORIGINS",
      "https://staging.example.edu, https://other.example.edu ,not a url",
    );
    const ok = callbackRequest(
      await seal(callback("https://staging.example.edu")),
    );
    expect(await (await guarded(ok)).text()).toBe("inner");
    expect(
      await (
        await guarded(
          callbackRequest(await seal(callback("https://other.example.edu"))),
        )
      ).text(),
    ).toBe("inner");
    innerCalls = [];
    expectRefused(
      await guarded(
        callbackRequest(
          await seal(callback("https://staging.example.edu.attacker.example")),
        ),
      ),
    );
  });

  it("a Vercel host only when it is listed exactly", async () => {
    const listed = "https://buzz-abc123def-sasegt.vercel.app";
    stubEnv("AUTH_PROXY_ALLOWED_ORIGINS", listed);
    const ok = callbackRequest(await seal(callback(listed)));
    expect(await (await guarded(ok)).text()).toBe("inner");
    innerCalls = [];
    for (const other of [
      "https://buzz-git-evil-sasegt.vercel.app",
      "https://buzz-git-feat-x-sasegt.vercel.app",
      "https://buzz-zzz999yyy-sasegt.vercel.app",
    ]) {
      expectRefused(
        await guarded(callbackRequest(await seal(callback(other)))),
      );
    }
  });
});

describe("guardRedirectProxy leaves everything else to Auth.js", () => {
  it("a state with no origin, an ordinary production sign-in", async () => {
    const req = callbackRequest(await seal(undefined));
    expect(await (await guarded(req)).text()).toBe("inner");
    expect(innerCalls).toEqual([req]);
  });

  it("a request with no state", async () => {
    const req = new Request(`${PRODUCTION}/api/auth/session`);
    expect(await (await guarded(req)).text()).toBe("inner");
    expect(innerCalls).toEqual([req]);
  });

  it("an empty state, which Auth.js takes for none", async () => {
    const req = new Request(`${PRODUCTION}/api/auth/callback/google?state=`);
    expect(await (await guarded(req)).text()).toBe("inner");
  });

  it("a POST whose body is not a form", async () => {
    const req = new Request(`${PRODUCTION}/api/auth/session`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: "{}",
    });
    expect(await (await guarded(req)).text()).toBe("inner");
  });
});

describe("guardRedirectProxy refuses a state it cannot read", () => {
  // Auth.js fails these too; refusing keeps the guard from depending on
  // reading a state the way Auth.js does.
  it("one that is not sealed at all", async () => {
    expectRefused(await guarded(callbackRequest("not-a-sealed-state")));
  });

  it("one sealed with another secret", async () => {
    const state = await seal(callback("https://attacker.example"), {
      secret: "x".repeat(40),
    });
    expectRefused(await guarded(callbackRequest(state)));
  });

  it("any state when there is no secret", async () => {
    const state = await seal(callback(PRODUCTION));
    for (const secret of [undefined, "", []]) {
      innerCalls = [];
      const noSecret = guardRedirectProxy(inner, { ...options, secret });
      expectRefused(await noSecret(callbackRequest(state)));
    }
  });

  it("an expired state", async () => {
    const state = await encode({
      secret: SECRET,
      salt: "encodedState",
      token: { origin: callback(PRODUCTION), random: "r" },
      maxAge: -60,
    });
    expectRefused(await guarded(callbackRequest(state)));
  });

  it("reads every secret Auth.js has, as it rotates them", async () => {
    const rotated = guardRedirectProxy(inner, {
      ...options,
      secret: ["n".repeat(40), SECRET],
    });
    const ok = callbackRequest(await seal(callback(PRODUCTION)));
    expect(await (await rotated(ok)).text()).toBe("inner");
    innerCalls = [];
    expectRefused(
      await rotated(
        callbackRequest(await seal(callback("https://attacker.example"))),
      ),
    );
  });
});

describe("guardRedirectProxy refuses a state given twice", () => {
  // Auth.js reads Object.fromEntries(url.searchParams): the last value wins.
  const evil = () => seal(callback("https://attacker.example"));
  const callbackWith = (pairs: [string, string][]) =>
    new Request(
      `${PRODUCTION}/api/auth/callback/google?${new URLSearchParams(pairs)}`,
    );
  const form = (pairs: [string, string][]) =>
    new Request(`${PRODUCTION}/api/auth/callback/google`, {
      method: "POST",
      headers: { "content-type": "application/x-www-form-urlencoded" },
      body: new URLSearchParams(pairs),
    });

  it("a harmless one first and a forged one last", async () => {
    expectRefused(
      await guarded(
        callbackWith([
          ["code", CODE],
          ["state", "junk"],
          ["state", await evil()],
        ]),
      ),
    );
  });

  it("a good one first and a forged one last", async () => {
    expectRefused(
      await guarded(
        callbackWith([
          ["code", CODE],
          ["state", await seal(callback(PRODUCTION))],
          ["state", await evil()],
        ]),
      ),
    );
  });

  it("a forged one first and a harmless one last", async () => {
    expectRefused(
      await guarded(
        callbackWith([
          ["code", CODE],
          ["state", await evil()],
          ["state", await seal(undefined)],
        ]),
      ),
    );
  });

  it("the same good state twice", async () => {
    const good = await seal(callback(PRODUCTION));
    expectRefused(
      await guarded(
        callbackWith([
          ["state", good],
          ["state", good],
        ]),
      ),
    );
  });

  it("one in the query and one in a form body", async () => {
    const good = await seal(callback(PRODUCTION));
    expectRefused(
      await guarded(
        new Request(`${PRODUCTION}/api/auth/callback/google?state=${good}`, {
          method: "POST",
          headers: { "content-type": "application/x-www-form-urlencoded" },
          body: new URLSearchParams({ state: await evil() }),
        }),
      ),
    );
  });

  it("two in a form body", async () => {
    expectRefused(
      await guarded(
        form([
          ["state", "junk"],
          ["state", await evil()],
        ]),
      ),
    );
  });
});

describe("with the real Auth.js callback", () => {
  const authConfig = {
    basePath: "/api/auth",
    secret: SECRET,
    trustHost: true,
    providers: [
      Google({
        clientId: "id",
        clientSecret: "secret",
        redirectProxyUrl: `${PRODUCTION}/api/auth`,
      }),
    ],
  };
  const auth = (req: Request) => Auth(req, authConfig);

  it("forwards the code to the state's origin unguarded: the hole", async () => {
    const state = await seal(callback("https://attacker.example"));
    const res = await auth(callbackRequest(state));
    expect(res.headers.get("Location")).toStartWith(
      `${callback("https://attacker.example")}?code=`,
    );
  });

  it("refuses the same request guarded, with the code nowhere in the answer", async () => {
    const state = await seal(callback("https://attacker.example"));
    const res = await guardRedirectProxy(auth, options)(callbackRequest(state));
    expect(res.status).toBe(302);
    expect(res.headers.get("Location")).toBe(ERROR_PAGE);
    expect(JSON.stringify([...res.headers])).not.toContain(CODE);
    expect(await res.text()).not.toContain(CODE);
  });

  it("refuses a good state first and a forged one last, which Auth.js reads last", async () => {
    const url = `${PRODUCTION}/api/auth/callback/google?${new URLSearchParams([
      ["code", CODE],
      ["state", await seal(callback(PRODUCTION))],
      ["state", await seal(callback("https://attacker.example"))],
    ])}`;
    // Unguarded, Auth.js forwards to the last state's origin.
    const unguarded = await auth(new Request(url));
    expect(unguarded.headers.get("Location")).toStartWith(
      `${callback("https://attacker.example")}?code=`,
    );
    const res = await guardRedirectProxy(auth, options)(new Request(url));
    expect(res.status).toBe(302);
    expect(res.headers.get("Location")).toBe(ERROR_PAGE);
  });

  it("refuses a junk state first and a forged one last", async () => {
    const url = `${PRODUCTION}/api/auth/callback/google?${new URLSearchParams([
      ["code", CODE],
      ["state", "junk"],
      ["state", await seal(callback("https://attacker.example"))],
    ])}`;
    const res = await guardRedirectProxy(auth, options)(new Request(url));
    expect(res.headers.get("Location")).toBe(ERROR_PAGE);
  });

  it("forwards the code into a path on the state's origin unguarded, an open redirect", async () => {
    const origin =
      "http://localhost:8080/redirect?url=https://attacker.example/c";
    const res = await auth(callbackRequest(await seal(origin)));
    expect(res.headers.get("Location")).toStartWith(`${origin}?code=`);
  });

  it("refuses that open redirect guarded, a blob URL and a bare hash", async () => {
    for (const origin of [
      "http://localhost:8080/redirect?url=https://attacker.example/c",
      `blob:${callback(PRODUCTION)}`,
      `${callback("http://localhost:3000")}#`,
    ]) {
      const state = await seal(origin);
      const res = await guardRedirectProxy(
        auth,
        options,
      )(callbackRequest(state));
      expect(res.status).toBe(302);
      expect(res.headers.get("Location")).toBe(ERROR_PAGE);
    }
  });

  it("still forwards to localhost and to a listed origin", async () => {
    stubEnv("AUTH_PROXY_ALLOWED_ORIGINS", "https://staging.example.edu");
    for (const origin of [
      "https://staging.example.edu",
      "http://localhost:3000",
    ]) {
      const state = await seal(callback(origin));
      const res = await guardRedirectProxy(
        auth,
        options,
      )(callbackRequest(state));
      expect(res.headers.get("Location")).toStartWith(
        `${callback(origin)}?code=`,
      );
    }
  });
});

describe("isAllowedProxyOrigin", () => {
  type Target = Parameters<typeof isAllowedProxyOrigin>[1];
  const target: Target = { siteUrl: PRODUCTION, callbackPath: CALLBACK_PATH };
  const check = (value: string, env = {}, t = target) =>
    isAllowedProxyOrigin(value, t, env);

  it("reads production from the site URL it is given, trailing slash or not", () => {
    const site = {
      siteUrl: "https://chapter.example.edu/",
      callbackPath: CALLBACK_PATH,
    };
    const ok = (origin: string) => check(callback(origin), {}, site);
    expect(ok("https://chapter.example.edu")).toBe(true);
    expect(ok("http://chapter.example.edu")).toBe(false);
    expect(ok(PRODUCTION)).toBe(false);
  });

  it("knows no production origin when none is given", () => {
    const none = { siteUrl: undefined, callbackPath: CALLBACK_PATH };
    expect(check(callback(PRODUCTION), {}, none)).toBe(false);
    expect(check(callback("http://localhost:3000"), {}, none)).toBe(true);
  });

  it("does not read the site URL from the environment", () => {
    const none = { siteUrl: undefined, callbackPath: CALLBACK_PATH };
    const env = { NEXT_PUBLIC_SITE_URL: PRODUCTION };
    expect(check(callback(PRODUCTION), env, none)).toBe(false);
  });

  it("takes the callback path it is given, not a fixed one", () => {
    const auth = { siteUrl: PRODUCTION, callbackPath: "/auth/callback/google" };
    expect(check(`${PRODUCTION}/auth/callback/google`, {}, auth)).toBe(true);
    expect(check(callback(PRODUCTION), {}, auth)).toBe(false);
  });

  it("allows an exact callback URL of production, localhost and a listed origin", () => {
    const env = { AUTH_PROXY_ALLOWED_ORIGINS: "https://staging.example.edu" };
    for (const origin of [
      PRODUCTION,
      "http://localhost:3000",
      "http://127.0.0.1:4173",
      "https://staging.example.edu",
    ]) {
      expect(check(callback(origin), env)).toBe(true);
    }
  });

  it("matches a listed entry written with capitals, :443 or a trailing slash", () => {
    for (const entry of [
      "HTTPS://Staging.Example.EDU",
      "https://staging.example.edu:443",
      "https://staging.example.edu/",
      "https://staging.example.edu:443/",
    ]) {
      const env = {
        AUTH_PROXY_ALLOWED_ORIGINS: `https://other.example, ${entry}`,
      };
      expect(check(callback("https://staging.example.edu"), env)).toBe(true);
      expect(check(callback("https://staging.example.edu:8443"), env)).toBe(
        false,
      );
    }
  });

  it("allows no Vercel host of the team unless it is listed exactly", () => {
    const hosts = [
      "https://buzz-abc123def-sasegt.vercel.app",
      "https://buzz-git-feat-x-sasegt.vercel.app",
      "https://buzz-git-evil-sasegt.vercel.app",
    ];
    for (const host of hosts) {
      expect(check(callback(host))).toBe(false);
      const env = { AUTH_PROXY_ALLOWED_ORIGINS: host };
      expect(check(callback(host), env)).toBe(true);
      expect(check(callback(`${host}:8443`), env)).toBe(false);
      // Listing an origin allows its callback URL and nothing else on it.
      expect(check(host, env)).toBe(false);
      expect(check(`${host}/elsewhere`, env)).toBe(false);
    }
  });
});
