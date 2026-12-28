import { OAuthAccountNotLinked } from "@auth/core/errors";
import { DrizzleAdapter } from "@auth/drizzle-adapter";
import { and, eq } from "drizzle-orm";
import { type DefaultSession, type NextAuthConfig } from "next-auth";
import type { Adapter } from "next-auth/adapters";
import GoogleProvider, { type GoogleProfile } from "next-auth/providers/google";

import { db } from "./db";
import type { UserRole } from "./roles";
import { SIGN_IN_FAILED } from "./sign-in-failed";
import { accounts, sessions, users, verificationTokens } from "./tables";

declare module "next-auth" {
  interface Session extends DefaultSession {
    user: {
      id: string;
      role: UserRole;
    } & DefaultSession["user"];
  }

  interface User {
    role?: UserRole;
  }
}

/**
 * The `user` handed to the session callback below is an `AdapterUser`, not the
 * `User` above, so the role has to be declared on both or the callback cannot
 * see the column the adapter selected.
 */
declare module "@auth/core/adapters" {
  interface AdapterUser {
    role: UserRole;
  }
}

async function storeEmailLowercase(user: {
  id?: string;
  email?: string | null;
}) {
  if (!user.id) return;
  const email = user.email?.trim().toLowerCase();
  if (email && email !== user.email) {
    await db.update(users).set({ email }).where(eq(users.id, user.id));
  }
}

const baseAdapter = DrizzleAdapter(db, {
  usersTable: users,
  accountsTable: accounts,
  sessionsTable: sessions,
  verificationTokensTable: verificationTokens,
});

/**
 * A removed account keeps its row, at an address no Google sign-in can have
 * (sites/backend/internal/rpc/member/removal.go). Nothing signs in to it.
 */
const isRemoved = (email: string) => email.endsWith("@removed.invalid");

/**
 * One identity per provider per user. Auth.js links an account it has never
 * seen to whichever user the flow resolved: the signed-in user if there is a
 * session (no step-up), else the user with the same email, else a new one. The
 * `signIn` callback cannot see that user (for an account not linked yet its
 * `user.id` is a fresh random UUID), but `linkAccount` always gets it as
 * `userId`. So the check lives here: a user who already has an account from this provider refuses a
 * second one. Without it, a stolen session cookie signs in with the thief's own
 * Google account and keeps access after the session rows are revoked. Auth.js
 * wraps adapter errors, so the visitor lands back on sign-in with
 * `error=Configuration` and the log says AdapterError; no
 * session is created and the existing one is left as it was.
 */
const linkAccount: NonNullable<Adapter["linkAccount"]> = async (account) => {
  const [user] = await db
    .select({ email: users.email })
    .from(users)
    .where(eq(users.id, account.userId))
    .limit(1);
  if (user && isRemoved(user.email)) {
    throw new OAuthAccountNotLinked("This account was removed");
  }
  const [existing] = await db
    .select({ userId: accounts.userId })
    .from(accounts)
    .where(
      and(
        eq(accounts.userId, account.userId),
        eq(accounts.provider, account.provider),
      ),
    )
    .limit(1);
  if (existing) {
    throw new OAuthAccountNotLinked(
      "This user already has an account from this provider",
    );
  }
  await baseAdapter.linkAccount?.(account);
};

/** A sign-in that was under way during a removal can leave a session behind. */
const getSessionAndUser: NonNullable<Adapter["getSessionAndUser"]> = async (
  token,
) => {
  const found = await baseAdapter.getSessionAndUser?.(token);
  return found && !isRemoved(found.user.email) ? found : null;
};

export const authConfig = {
  pages: { signIn: SIGN_IN_FAILED, error: SIGN_IN_FAILED },
  // Vercel (and any reverse proxy) sets the host header; Auth.js needs to
  // trust it or every callback URL is built against localhost.
  trustHost: true,
  // Google only. Any Google account may join; there is no school-domain gate.
  // Credentials are read from AUTH_GOOGLE_ID / AUTH_GOOGLE_SECRET.
  // One Google identity per user. allowDangerousEmailAccountLinking lets a
  // Google login attach to a user row that already exists with the same
  // address. Without it, an officer seeded straight into the database cannot
  // sign in at all — Auth.js throws OAuthAccountNotLinked. It is safe only
  // because of two checks below: the signIn callback refuses a Google profile
  // whose email_verified is not true, and the adapter's linkAccount refuses to
  // attach a Google account to a user who already has one. So linking by email
  // only ever lands on a user with no Google identity yet, and a session cannot
  // pick up a second one.
  providers: [
    GoogleProvider({
      allowDangerousEmailAccountLinking: true,
      // Without this, Google signs a browser with one account straight back in
      // to it, so signing out could not switch accounts.
      authorization: { params: { prompt: "select_account" } },
      // Auth.js's default profile, less the picture: it would go in `image`, a
      // varchar(255) that no page shows, and a longer URL fails the insert, so
      // that person could never sign up. `id` becomes the provider account id,
      // so it must stay `sub`.
      profile: (claims: GoogleProfile) => {
        const named: {
          name?: string;
          nickname?: string;
          preferred_username?: string;
        } = claims;
        const name = named.name ?? named.nickname ?? named.preferred_username;
        return {
          id: claims.sub,
          // Cut by code point, which is how Postgres counts a varchar.
          name: name && Array.from(name).slice(0, 255).join(""),
          email: claims.email,
          image: null,
        };
      },
    }),
  ],
  adapter: { ...baseAdapter, linkAccount, getSessionAndUser },
  session: {
    strategy: "database",
    maxAge: 30 * 24 * 60 * 60,
    updateAge: 24 * 60 * 60,
  },
  cookies: {
    sessionToken: {
      name:
        process.env.NODE_ENV === "production"
          ? "__Secure-authjs.session-token"
          : "authjs.session-token",
      options: {
        httpOnly: true,
        sameSite: "lax",
        path: "/",
        secure: process.env.NODE_ENV === "production",
      },
    },
  },
  events: {
    /**
     * Store email lowercase so roster search and the unique index agree.
     * Officer access is the `role` column — ADMIN or SUPER_ADMIN. Role changes
     * happen in the roster, and only a super admin can make them. Never from
     * an env allowlist on sign-in.
     */
    createUser: ({ user }) => storeEmailLowercase(user),
    signIn: ({ user }) => storeEmailLowercase(user),
  },
  callbacks: {
    // Auth.js never reads Google's email_verified; the email-linking above
    // trusts the address, so this is where it is checked. Runs for every Google
    // sign-in, linked or not. The id_token carries a boolean, but Google's own
    // examples show the string "true", and refusing that would lock every
    // member out, so both count.
    signIn: ({ account, profile }) =>
      account?.provider === "google"
        ? profile?.email_verified === true ||
          (profile?.email_verified as unknown) === "true"
        : true,
    // Database sessions, so `user` is the freshly-read row: carrying the role
    // here costs no extra query, and a revoked officer loses access on their
    // next request rather than whenever a token happens to expire.
    // Build the result field by field: with database sessions `session` is the
    // stored row, so spreading it would put `sessionToken` in the JSON that
    // /api/auth/session hands to any script on the page.
    session: ({ session, user }) => ({
      expires: session.expires,
      user: {
        ...session.user,
        id: user.id,
        role: user.role ?? "MEMBER",
      },
    }),
  },
} satisfies NextAuthConfig;
