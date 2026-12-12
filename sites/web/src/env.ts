import { createEnv } from "@t3-oss/env-nextjs";
import { z } from "zod";

/**
 * Production (Vercel production or NODE_ENV=production without skip) requires
 * the portal secrets. Local and preview builds can leave them empty so the
 * public site still prerenders; the portal then fails per-request instead.
 */
const requirePortalSecrets =
  process.env.VERCEL_ENV === "production" ||
  (process.env.NODE_ENV === "production" &&
    process.env.VERCEL_ENV !== "preview" &&
    process.env.VERCEL_ENV !== "development");

const secret = requirePortalSecrets ? z.string().min(1) : z.string().optional();
/** Auth.js rejects secrets shorter than 32 characters at runtime. */
const authSecret = requirePortalSecrets
  ? z.string().min(32)
  : z.string().optional();

export const env = createEnv({
  server: {
    AUTH_SECRET: authSecret,
    AUTH_GOOGLE_ID: secret,
    AUTH_GOOGLE_SECRET: secret,
    /**
     * Canonical Auth.js origin. Leave unset so the request host is used; the
     * Google callback is pinned via AUTH_REDIRECT_PROXY_URL instead. Do not set
     * it in production: sign-in cookies belong to the host the member started
     * on, so a sign-in on any host other than this one (a generated deployment
     * URL, a second domain) would return from Google to it without them and
     * fail. A forged host cannot steer a code anyway, because production's
     * proxy refuses an origin it does not know (AUTH_PROXY_ALLOWED_ORIGINS).
     */
    AUTH_URL: z.url().optional(),
    /**
     * Stable Auth.js path Google always returns to. Leave unset: packages/auth
     * derives it as `${SITE_URL}/api/auth`. Set it to sign in locally through
     * another origin.
     */
    AUTH_REDIRECT_PROXY_URL: z.url().optional(),
    /**
     * Extra origins production's Google redirect proxy may send a code to,
     * comma separated, each an exact origin (`https://staging.example.edu`).
     * Leave unset: production, and `http://localhost` and `http://127.0.0.1` on
     * any port, are always allowed (packages/auth/src/proxy-guard.ts). Set it
     * for any other origin that signs in through production, such as a second
     * domain. A Vercel preview can sign in this way only if it shares
     * production's AUTH_SECRET, which the repo advises against. If you accept
     * that, list only an immutable deployment URL (`https://buzz-<hash>-sasegt.vercel.app`),
     * never a `-git-` branch URL, which serves whatever was last pushed, and
     * remove it when done.
     */
    AUTH_PROXY_ALLOWED_ORIGINS: z
      .string()
      .refine(
        (list) =>
          list.split(",").every((origin) => URL.canParse(origin.trim())),
        "must be comma separated URLs",
      )
      .optional(),
    /**
     * The public origin, canonical for every URL the site prints. Leave unset:
     * next.config.ts takes Vercel's production domain, or localhost in dev (see
     * public-config.ts).
     */
    SITE_URL: z.url().optional(),
    DATABASE_URL: requirePortalSecrets ? z.url() : z.url().optional(),
    /**
     * Proves to the Go backend that a call came from this app. The backend
     * refuses any secret shorter than 32 characters. Optional until something
     * calls the backend, so the build never needs it yet.
     */
    BACKEND_INTERNAL_SECRET: z.string().min(32).optional(),
    NODE_ENV: z
      .enum(["development", "test", "production"])
      .default("development"),
    VERCEL_ENV: z.enum(["production", "preview", "development"]).optional(),
  },

  client: {
    /**
     * Google Search Console HTML-tag token. Optional. When set, the root
     * layout emits `metadata.verification.google`. Leave unset until Search
     * Console issues a token — do not commit one.
     */
    NEXT_PUBLIC_GOOGLE_SITE_VERIFICATION: z.string().min(1).optional(),
    /**
     * Where /status reads the uptime JSON. Leave unset: next.config.ts builds
     * the raw.githubusercontent.com address of this repository's `uptime-data`
     * branch from the Vercel or GitHub environment.
     */
    NEXT_PUBLIC_UPTIME_URL: z.url().optional(),
  },

  runtimeEnv: {
    AUTH_SECRET: process.env.AUTH_SECRET,
    AUTH_GOOGLE_ID: process.env.AUTH_GOOGLE_ID,
    AUTH_GOOGLE_SECRET: process.env.AUTH_GOOGLE_SECRET,
    AUTH_URL: process.env.AUTH_URL,
    AUTH_REDIRECT_PROXY_URL: process.env.AUTH_REDIRECT_PROXY_URL,
    AUTH_PROXY_ALLOWED_ORIGINS: process.env.AUTH_PROXY_ALLOWED_ORIGINS,
    SITE_URL: process.env.SITE_URL,
    DATABASE_URL: process.env.DATABASE_URL,
    BACKEND_INTERNAL_SECRET: process.env.BACKEND_INTERNAL_SECRET,
    NODE_ENV: process.env.NODE_ENV,
    VERCEL_ENV: process.env.VERCEL_ENV,
    NEXT_PUBLIC_GOOGLE_SITE_VERIFICATION:
      process.env.NEXT_PUBLIC_GOOGLE_SITE_VERIFICATION,
    NEXT_PUBLIC_UPTIME_URL: process.env.NEXT_PUBLIC_UPTIME_URL,
  },
  skipValidation: !!process.env.SKIP_ENV_VALIDATION,
  emptyStringAsUndefined: true,
});
