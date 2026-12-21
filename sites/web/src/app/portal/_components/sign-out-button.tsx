"use client";

import { Button } from "~/components/ui/button";
import { clearQueryCache } from "~/rpc/browser-query-client";
import { signOutOfPortal } from "./auth-actions";

/**
 * Sign out. A form post, so it works with JavaScript still loading. Once
 * hydrated, the submit also clears the browser's query cache: the server
 * action's redirect is a soft navigation, so the cache would outlive the user.
 */
export function SignOutButton() {
  return (
    <form action={signOutOfPortal} onSubmit={clearQueryCache}>
      <Button
        type="submit"
        variant="ghost"
        size="sm"
        className="text-ink-muted hover:text-navy hover:bg-cream active:bg-sand/60 text-body-sm min-h-11 w-full justify-start rounded-md px-3 font-semibold"
      >
        Sign out
      </Button>
    </form>
  );
}
