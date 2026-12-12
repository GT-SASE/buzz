/**
 * Production is the Google redirect proxy: Auth.js forwards the code to the
 * `origin` inside the sealed state, whatever it is. The guard in front of the
 * handlers refuses any origin that is not production, localhost or one of this
 * project's Vercel deployments. States here are sealed with Auth.js's own
 * `encode`, as a holder of AUTH_SECRET would, and the control cases run the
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
const ERROR_PAGE = "/api/auth/error?error=AccessDenied";

const callback = (origin: string) => `${origin}/api/auth/callback/google`;

/** A state as Auth.js seals it: salt `encodedState`, payload `{ origin, random }`. */
function seal(origin: unknown, { secret = SECRET }: { secret?: string } = {}) {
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
const guarded = guardRedirectProxy(inner);

function expectRefused(res: Response) {
  expect(res.status).toBe(302);
  expect(res.headers.get("Location")).toBe(ERROR_PAGE);
  expect(JSON.stringify([...res.headers])).not.toContain(CODE);
  expect(innerCalls).toHaveLength(0);
}

beforeEach(() => {
  innerCalls = [];
  stubEnv("AUTH_SECRET", SECRET);
  stubEnv("NEXT_PUBLIC_SITE_URL", PRODUCTION);
  stubEnv("AUTH_PROXY_ALLOWED_ORIGINS", "");
  stubEnv("VERCEL_PROJECT_NAME", "");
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

  it("when the project is renamed, for the old name", async () => {
    stubEnv("VERCEL_PROJECT_NAME", "buzzsase");
    expectRefused(
      await guarded(
        callbackRequest(
          await seal(callback("https://buzz-abc123def-sasegt.vercel.app")),
        ),
      ),
    );
  });
});

describe("guardRedirectProxy lets an allowed origin through to Auth.js", () => {
  const allowed = [
    ["production", callback(PRODUCTION)],
    ["localhost on any port", callback("http://localhost:3000")],
    ["localhost with no port", callback("http://localhost")],
    ["127.0.0.1 on any port", callback("http://127.0.0.1:4173")],
    ["a deployment URL", callback("https://buzz-abc123def-sasegt.vercel.app")],
    [
      "a branch URL",
      callback("https://buzz-git-fix-auth-proxy-sasegt.vercel.app"),
    ],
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

  it("deployments of the project Vercel names", async () => {
    stubEnv("VERCEL_PROJECT_NAME", "buzzsase");
    const ok = callbackRequest(
      await seal(callback("https://buzzsase-git-x-sasegt.vercel.app")),
    );
    expect(await (await guarded(ok)).text()).toBe("inner");
  });
});

describe("guardRedirectProxy leaves everything else to Auth.js", () => {
  it("a state with no origin, an ordinary production sign-in", async () => {
    const req = callbackRequest(await seal(undefined));
    expect(await (await guarded(req)).text()).toBe("inner");
    expect(innerCalls).toEqual([req]);
  });

  it("a state that does not decode", async () => {
    const res = await guarded(callbackRequest("not-a-sealed-state"));
    expect(await res.text()).toBe("inner");
    expect(innerCalls).toHaveLength(1);
  });

  it("a state sealed with another secret, which Auth.js cannot read either", async () => {
    const state = await seal(callback("https://attacker.example"), {
      secret: "x".repeat(40),
    });
    expect(await (await guarded(callbackRequest(state))).text()).toBe("inner");
  });

  it("a request with no state", async () => {
    const req = new Request(`${PRODUCTION}/api/auth/session`);
    expect(await (await guarded(req)).text()).toBe("inner");
    expect(innerCalls).toEqual([req]);
  });

  it("a state when AUTH_SECRET is unset", async () => {
    const state = await seal(callback("https://attacker.example"));
    delete process.env.AUTH_SECRET;
    delete process.env.NEXTAUTH_SECRET;
    expect(await (await guarded(callbackRequest(state))).text()).toBe("inner");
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
    const res = await guardRedirectProxy(auth)(callbackRequest(state));
    expect(res.status).toBe(302);
    expect(res.headers.get("Location")).toBe(ERROR_PAGE);
    expect(JSON.stringify([...res.headers])).not.toContain(CODE);
    expect(await res.text()).not.toContain(CODE);
  });

  it("still forwards to a preview and to localhost", async () => {
    for (const origin of [
      "https://buzz-git-fix-sasegt.vercel.app",
      "http://localhost:3000",
    ]) {
      const state = await seal(callback(origin));
      const res = await guardRedirectProxy(auth)(callbackRequest(state));
      expect(res.headers.get("Location")).toStartWith(
        `${callback(origin)}?code=`,
      );
    }
  });
});

describe("isAllowedProxyOrigin", () => {
  it("reads production from NEXT_PUBLIC_SITE_URL, trailing slash or not", () => {
    const env = { NEXT_PUBLIC_SITE_URL: "https://chapter.example.edu/" };
    expect(
      isAllowedProxyOrigin(callback("https://chapter.example.edu"), env),
    ).toBe(true);
    expect(
      isAllowedProxyOrigin(callback("http://chapter.example.edu"), env),
    ).toBe(false);
    expect(isAllowedProxyOrigin(callback(PRODUCTION), env)).toBe(false);
  });

  it("knows no production origin when none is set", () => {
    expect(isAllowedProxyOrigin(callback(PRODUCTION), {})).toBe(false);
    expect(isAllowedProxyOrigin(callback("http://localhost:3000"), {})).toBe(
      true,
    );
  });

  it("escapes the project name it puts in the pattern", () => {
    const env = { VERCEL_PROJECT_NAME: "my.app" };
    expect(
      isAllowedProxyOrigin("https://my.app-abc123def-sasegt.vercel.app", env),
    ).toBe(true);
    expect(
      isAllowedProxyOrigin("https://myxapp-abc123def-sasegt.vercel.app", env),
    ).toBe(false);
  });
});
