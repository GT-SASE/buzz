import NextAuth, { type NextAuthConfig } from "next-auth";
import { cache } from "react";

import { authConfig } from "./config";
import { guardRedirectProxy } from "./proxy-guard";

// Google only has the production callback registered. SITE_URL is the production
// origin on Vercel, previews included (sites/web/public-config.ts), so a preview
// sends that redirect_uri and then bounces back after Google returns. next.config.ts
// puts the value in NEXT_PUBLIC_SITE_URL, which the build inlines here.
if (process.env.NEXT_PUBLIC_SITE_URL) {
  process.env.AUTH_REDIRECT_PROXY_URL ??= `${process.env.NEXT_PUBLIC_SITE_URL}/api/auth`;
}

const {
  auth: uncachedAuth,
  handlers: authHandlers,
  signIn,
  signOut,
} = NextAuth(authConfig);

// Production answers the Google callback for every preview, so it must not
// forward a code to an origin it does not know (proxy-guard.ts). `NextAuth`
// has just filled `authConfig.secret` in place, the very secret(s) Auth.js seals
// and reads states with. NEXT_PUBLIC_SITE_URL is written out in full because
// Next inlines only that literal; read through a variable it is undefined at
// runtime.
const guard = {
  secret: (authConfig as NextAuthConfig).secret,
  siteUrl: process.env.NEXT_PUBLIC_SITE_URL,
};
const handlers = {
  GET: guardRedirectProxy(authHandlers.GET, guard),
  POST: guardRedirectProxy(authHandlers.POST, guard),
};

const auth = cache(uncachedAuth);

export { auth, handlers, signIn, signOut };
