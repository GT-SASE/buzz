"use client";

import { useActionState } from "react";

import {
  RemovalTerms,
  RemoveAccountForm,
} from "~/app/portal/_components/remove-account-form";
import { clearQueryCache } from "~/rpc/browser-query-client";
import { removeOwnAccount } from "./remove-own-account";

export function RemoveAccountSettings({ officer }: { officer: boolean }) {
  const [error, action, pending] = useActionState(removeOwnAccount, null);

  return (
    <div className="mx-auto w-full max-w-lg px-5 pb-14 sm:px-6">
      <h2 className="text-navy-deep border-navy-deep border-b-2 pb-2 text-xl font-extrabold tracking-tight">
        Remove your account.
      </h2>
      {officer ? (
        <p className="text-ink-muted text-body-sm mt-4">
          Officers and super admins cannot remove their own account. Ask a super
          admin to change your role to Member first.
        </p>
      ) : (
        <div className="mt-4 grid gap-4">
          <RemovalTerms whose="your" />
          <RemoveAccountForm
            action={action}
            pending={pending}
            error={error}
            label="Remove my account"
            // As signing out does: the cache would otherwise outlive the member.
            onSubmit={clearQueryCache}
          />
        </div>
      )}
    </div>
  );
}
