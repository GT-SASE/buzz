import NextAuth, { type NextAuthConfig } from "next-auth";
import { cache } from "react";

import { authConfig } from "./config";
import { guardRedirectProxy } from "./proxy-guard";

// Google only has the production callback registered. SITE_URL is the production
// origin on Vercel, previews included (sites/web/public-config.ts), so a preview
// sends that redirect_uri and production should bounce back after Google returns.
// It cannot on a preview with an AUTH_SECRET of its own: production refuses a
// state it cannot decode, so that sign-in ends on the Auth.js error page.
// next.config.ts puts the value in NEXT_PUBLIC_SITE_URL, which the build inlines here.
if (process.env.NEXT_PUBLIC_SITE_URL) {
  process.env.AUTH_REDIRECT_PROXY_URL ??= `${process.env.NEXT_PUBLIC_SITE_URL}/api/auth`;
}

const {
  auth: uncachedAuth,
  handlers: authHandlers,
  signIn,
  signOut,
} = NextAuth(authConfig);

// Production answers the Google callback for every origin that signs in through
// it, so it must not forward a code to an origin it does not know
// (proxy-guard.ts). `NextAuth` has just filled `authConfig.secret` and
// `authConfig.basePath` in place: the secret(s) Auth.js seals and reads states
// with, and the path its callback URL (a sender's `origin`) ends in.
// NEXT_PUBLIC_SITE_URL is written out in full because Next inlines only that
// literal; read through a variable it is undefined at runtime.
const guard = {
  secret: (authConfig as NextAuthConfig).secret,
  siteUrl: process.env.NEXT_PUBLIC_SITE_URL,
  callbackPath: `${(authConfig as NextAuthConfig).basePath ?? ""}/callback/google`,
};
const handlers = {
  GET: guardRedirectProxy(authHandlers.GET, guard),
  POST: guardRedirectProxy(authHandlers.POST, guard),
};

const auth = cache(uncachedAuth);

export { auth, handlers, signIn, signOut };
