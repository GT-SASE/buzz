"use client";

import { useMutation } from "@connectrpc/connect-query";
import type { UserRole } from "@buzz/auth/roles";
import { useRef, useState } from "react";
import { toast } from "sonner";

import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";

import { revalidateBoard } from "~/app/portal/(member)/admin/elections/revalidate-board";
import { roleLabel } from "~/app/portal/_lib/roles";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "~/components/ui/alert-dialog";
import { Button } from "~/components/ui/button";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select";
import { dropCache } from "~/rpc/drop-cache";
import { errorText } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import { roleValue } from "~/rpc/shapes-a";

const ROLE_OPTIONS: { value: UserRole; label: string }[] = [
  { value: "MEMBER", label: "Member" },
  { value: "ADMIN", label: "Officer" },
  { value: "SUPER_ADMIN", label: "Super admin" },
];

function roleChangeBody(role: UserRole) {
  switch (role) {
    case "MEMBER":
      return "They lose officer tools the next time they load the portal.";
    case "SUPER_ADMIN":
      return "They keep every officer tool, and they will be able to change anyone's role.";
    case "ADMIN":
      return "They will see the officer tools the next time they load the portal.";
  }
}

/**
 * The one role control, on the member's page and the handover list. Only mounted
 * for a super admin, and the procedure refuses anyone else who calls it anyway.
 * Key it on the role, so that a change that landed remounts it.
 */
export function RolePicker({
  memberId,
  role,
  displayName,
  select = true,
  shortcut,
  onSaved,
}: {
  memberId: string;
  role: UserRole;
  displayName: string;
  /** False leaves only the shortcut. */
  select?: boolean;
  /** One button for the usual change, behind the same confirm step. */
  shortcut?: { role: UserRole; label: string };
  /**
   * Where focus goes after a change, for a list whose row moves or remounts and
   * so has nothing left to give the focus back to.
   */
  onSaved?: () => void;
}) {
  const invalidate = useInvalidate();
  const [next, setNext] = useState<UserRole | null>(null);
  const saved = useRef(false);
  // The mutation lives here so a refusal closes this dialog before it is
  // reported: an error written to the page behind an open modal is hidden from
  // everyone, screen readers included. A success remounts the picker (it is
  // keyed on the role), which closes the dialog as well.
  const setRole = useMutation(MemberService.method.setRole, {
    onSuccess: async () => {
      saved.current = true;
      // `next` is still the role that was asked for: the dialog cannot close
      // while the call is out.
      toast.success(`${displayName} is now ${roleLabel(next ?? role)}.`);
      await invalidate(
        MemberService.method.byId,
        MemberService.method.list,
        MemberService.method.metrics,
        MemberService.method.handover,
      );
      // Who still has officer access decides which holders of a shared title
      // the board keeps after a special election.
      await dropCache(
        revalidateBoard,
        "Role saved. The public board may take a moment to update.",
      );
    },
    onError: (error) => {
      setNext(null);
      toast.error(errorText(error));
    },
  });
  const pending = setRole.isPending;

  return (
    <>
      {select && (
        <Select
          value={role}
          disabled={pending}
          onValueChange={(value) => {
            if (value !== role) setNext(value as UserRole);
          }}
        >
          <SelectTrigger
            aria-label={`Role for ${displayName}`}
            className="h-auto min-h-11 w-44"
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {ROLE_OPTIONS.map((option) => (
              <SelectItem key={option.value} value={option.value}>
                {option.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      )}
      {shortcut && (
        <Button
          type="button"
          variant="outline"
          disabled={pending}
          aria-label={`${shortcut.label}: ${displayName}`}
          onClick={() => setNext(shortcut.role)}
          className="min-h-11 w-full sm:w-auto"
        >
          {shortcut.label}
        </Button>
      )}
      <AlertDialog
        open={next !== null}
        onOpenChange={(open) => {
          if (!open && !pending) setNext(null);
        }}
      >
        <AlertDialogContent
          onCloseAutoFocus={(event) => {
            if (saved.current && onSaved) {
              event.preventDefault();
              onSaved();
            }
          }}
        >
          <AlertDialogHeader>
            <AlertDialogTitle>
              Change {displayName} to {next ? roleLabel(next) : "this role"}?
            </AlertDialogTitle>
            <AlertDialogDescription>
              {next ? roleChangeBody(next) : ""}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={pending}>Cancel</AlertDialogCancel>
            <AlertDialogAction
              disabled={pending || next === null}
              className={
                next === "MEMBER"
                  ? "bg-destructive hover:bg-destructive/90 text-white"
                  : undefined
              }
              onClick={(event) => {
                event.preventDefault();
                if (next) {
                  setRole.mutate({ userId: memberId, role: roleValue(next) });
                }
              }}
            >
              {pending ? "Saving..." : "Change role"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
