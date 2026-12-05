import NextAuth from "next-auth";
import { cache } from "react";

import { authConfig } from "./config";

// Google only has the production callback registered. SITE_URL is the production
// origin on Vercel, previews included (sites/web/public-config.ts), so a preview
// sends that redirect_uri and then bounces back after Google returns. next.config.ts
// puts the value in NEXT_PUBLIC_SITE_URL, which the build inlines here.
if (process.env.NEXT_PUBLIC_SITE_URL) {
  process.env.AUTH_REDIRECT_PROXY_URL ??= `${process.env.NEXT_PUBLIC_SITE_URL}/api/auth`;
}

const { auth: uncachedAuth, handlers, signIn, signOut } = NextAuth(authConfig);

const auth = cache(uncachedAuth);

export { auth, handlers, signIn, signOut };
