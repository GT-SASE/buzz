/**
 * The route handlers `@buzz/auth` really exports: NextAuth built from the real
 * config, with the proxy guard in front. The guard must use the secret Auth.js
 * uses (here only AUTH_SECRET_1 is set, which Auth.js accepts and a guard that
 * read AUTH_SECRET would miss) and the site URL the app was built with.
 */
import { encode } from "@auth/core/jwt";
import {
  afterAll,
  afterEach,
  beforeEach,
  expect,
  it,
  mock,
  spyOn,
} from "bun:test";

import { stubEnv, unsetEnv, unstubAllEnvs } from "../helpers/env";

const SECRET = "k".repeat(40);
const SITE = "https://chapter.example.edu";
const CODE = "4/0AVictimCode";
const ERROR_PAGE = "/portal/signin/failed?error=OAuthCallbackError";

unsetEnv("AUTH_SECRET");
unsetEnv("NEXTAUTH_SECRET");
unsetEnv("AUTH_URL");
unsetEnv("AUTH_REDIRECT_PROXY_URL");
unsetEnv("AUTH_PROXY_ALLOWED_ORIGINS");
stubEnv("AUTH_SECRET_1", SECRET);
stubEnv("AUTH_GOOGLE_ID", "id");
stubEnv("AUTH_GOOGLE_SECRET", "secret");
stubEnv("NEXT_PUBLIC_SITE_URL", SITE);
const { handlers } = await import("../../packages/auth/src/index");

afterAll(unstubAllEnvs);

beforeEach(() => {
  spyOn(console, "warn").mockImplementation(() => undefined);
  spyOn(console, "error").mockImplementation(() => undefined);
});

afterEach(() => {
  mock.restore();
  unsetEnv("AUTH_PROXY_ALLOWED_ORIGINS");
});

const callback = (origin: string) => `${origin}/api/auth/callback/google`;

/** A state whose `origin` is exactly `value`, sealed with the secret Auth.js uses. */
const sealedValue = (value: string) =>
  encode({
    secret: SECRET,
    salt: "encodedState",
    token: { origin: value, random: "r" },
    maxAge: 60 * 15,
  });

const sealed = (origin: string) => sealedValue(callback(origin));

/** The route handler takes a NextRequest; a plain Request is all it reads. */
type RouteRequest = Parameters<typeof handlers.GET>[0];

const getWithState = (state: string) =>
  handlers.GET(
    new Request(
      `${SITE}/api/auth/callback/google?${new URLSearchParams({
        code: CODE,
        state,
      })}`,
    ) as RouteRequest,
  );

const get = async (origin: string) => getWithState(await sealed(origin));

it("refuses a state naming a foreign origin, sealed with the secret Auth.js uses", async () => {
  const res = await get("https://attacker.example");
  expect(res.status).toBe(302);
  expect(res.headers.get("Location")).toBe(ERROR_PAGE);
  expect(JSON.stringify([...res.headers])).not.toContain(CODE);
});

it("refuses the production origin of another build", async () => {
  const res = await get("https://buzz.example");
  expect(res.headers.get("Location")).toBe(ERROR_PAGE);
});

it("refuses a Vercel preview host, however it is named", async () => {
  for (const origin of [
    "https://buzz-abc123def-sasegt.vercel.app",
    "https://buzz-git-feat-x-sasegt.vercel.app",
    "https://buzz-git-evil-sasegt.vercel.app",
  ]) {
    const res = await get(origin);
    expect(res.headers.get("Location")).toBe(ERROR_PAGE);
    expect(JSON.stringify([...res.headers])).not.toContain(CODE);
  }
});

it("sends a code on to a Vercel preview only when it is listed exactly", async () => {
  const preview = "https://buzz-abc123def-sasegt.vercel.app";
  stubEnv("AUTH_PROXY_ALLOWED_ORIGINS", preview);
  const res = await get(preview);
  expect(res.headers.get("Location")).toStartWith(`${callback(preview)}?code=`);
  const other = await get("https://buzz-git-evil-sasegt.vercel.app");
  expect(other.headers.get("Location")).toBe(ERROR_PAGE);
});

it("refuses a path on an allowed origin, which would carry the code on", async () => {
  const res = await getWithState(
    await sealedValue(
      "http://localhost:8080/redirect?url=https://attacker.example/c",
    ),
  );
  expect(res.headers.get("Location")).toBe(ERROR_PAGE);
  expect(JSON.stringify([...res.headers])).not.toContain(CODE);
});

it("sends a code on to localhost", async () => {
  const res = await get("http://localhost:3000");
  expect(res.headers.get("Location")).toStartWith(
    `${callback("http://localhost:3000")}?code=`,
  );
});

it("lets the build's own site URL on to Auth.js, which does not forward it", async () => {
  const res = await get(SITE);
  const location = res.headers.get("Location") ?? "";
  // Auth.js's own answer is a full address; the guard's is a path.
  expect(location).toStartWith(`${SITE}/portal/signin/failed?error=`);
  expect(location).not.toContain(CODE);
});
