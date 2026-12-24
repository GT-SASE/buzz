"use client";

import { MentorshipService } from "@buzz/contract/gen/buzz/v1/mentorship_pb";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { toast } from "sonner";

import { QueryError } from "~/app/portal/_components/query-error";
import { Badge } from "~/components/ui/badge";
import { Action } from "~/app/portal/_components/controls";
import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select";
import { Skeleton } from "~/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
import { cn } from "~/lib/utils";
import { semesterLabel } from "~/lib/terms";
import { errorText } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import {
  mentorshipStatus,
  toGroups,
  toRoster,
  type Group,
  type RosterRow,
} from "~/rpc/mentorship";

type Row = RosterRow;

const NO_GROUP = "none";

function GroupPicker({
  row,
  groups,
  busy,
  onAssign,
}: {
  row: Row;
  groups: Group[];
  busy: boolean;
  onAssign: (groupId: string | null) => void;
}) {
  if (row.status === "withdrawn") return null;
  return (
    <Select
      value={row.groupId ?? NO_GROUP}
      disabled={busy || groups.length === 0}
      onValueChange={(value) => onAssign(value === NO_GROUP ? null : value)}
    >
      <SelectTrigger
        aria-label={`Kin group for ${row.name ?? row.email}`}
        className="h-auto min-h-11 w-full min-w-40 text-sm md:w-44"
      >
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value={NO_GROUP}>No group</SelectItem>
        {groups.map((group) => (
          <SelectItem key={group.id} value={group.id}>
            {group.name}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

function RowActions({
  row,
  busy,
  onEnroll,
  onAward,
  onRemove,
}: {
  row: Row;
  busy: boolean;
  onEnroll: () => void;
  onAward: () => void;
  onRemove: () => void;
}) {
  return (
    <div className="flex flex-wrap gap-2 md:justify-end">
      {row.status !== "enrolled" && (
        <Action tone="primary" disabled={busy} onClick={onEnroll}>
          Enroll
        </Action>
      )}
      {row.status === "enrolled" && (
        <>
          <Action tone="quiet" disabled={busy} onClick={onAward}>
            +5 pts
          </Action>
          <ConfirmDialog
            title={`Remove ${row.name ?? row.email} from SASE KIN?`}
            body="They come off the roster and out of their kin group. They can sign up again from the portal."
            action="Remove"
            danger
            onConfirm={onRemove}
          >
            <Action tone="quiet" disabled={busy}>
              Remove
            </Action>
          </ConfirmDialog>
        </>
      )}
    </div>
  );
}

export function MentorshipRoster({
  semester,
  readOnly,
}: {
  semester: string;
  readOnly: boolean;
}) {
  const invalidate = useInvalidate();
  const listing = useQuery(
    MentorshipService.method.list,
    { semester },
    { select: toRoster },
  );
  const groups = useQuery(
    MentorshipService.method.groups,
    { semester },
    { select: toGroups },
  );
  const assign = useMutation(MentorshipService.method.assignGroup, {
    onSuccess: async () => {
      toast.success("Group updated.");
      await invalidate(
        MentorshipService.method.list,
        MentorshipService.method.groups,
      );
    },
    onError: (error) => toast.error(errorText(error)),
  });
  const setStatus = useMutation(MentorshipService.method.setStatus, {
    onSuccess: async () => {
      toast.success("Updated.");
      await invalidate(
        MentorshipService.method.list,
        MentorshipService.method.groups,
      );
    },
    onError: (error) => toast.error(errorText(error)),
  });
  const award = useMutation(MentorshipService.method.awardPoints, {
    onSuccess: async ({ signup }) => {
      toast.success(`Now ${signup?.points ?? 0} KIN points.`);
      await invalidate(MentorshipService.method.list);
    },
    onError: (error) => toast.error(errorText(error)),
  });

  if (listing.isPending) {
    return (
      <div className="grid gap-3">
        <Skeleton className="h-12 w-full" />
        <Skeleton className="h-12 w-full" />
      </div>
    );
  }

  if (listing.error) {
    return <QueryError query={listing} />;
  }

  const rows = listing.data ?? [];
  if (rows.length === 0) {
    return (
      <p className="text-ink-muted text-body">
        {readOnly
          ? `Nobody signed up in ${semesterLabel(semester)}.`
          : "Nobody has signed up yet this year. Members use SASE KIN in the portal."}
      </p>
    );
  }

  const busy = (row: Row) =>
    [setStatus, award, assign].some(
      (mutation) =>
        mutation.isPending && mutation.variables?.userId === row.userId,
    );
  const groupList = groups.data ?? [];
  const groupName = (row: Row) =>
    groupList.find((group) => group.id === row.groupId)?.name ?? "No group";
  const picker = (row: Row) =>
    readOnly ? (
      <span className="text-navy-deep text-body-sm font-medium">
        {groupName(row)}
      </span>
    ) : (
      <GroupPicker
        row={row}
        groups={groupList}
        busy={busy(row)}
        onAssign={(groupId) =>
          assign.mutate({ userId: row.userId, groupId: groupId ?? undefined })
        }
      />
    );
  const actions = (row: Row) =>
    readOnly ? null : (
      <RowActions
        row={row}
        busy={busy(row)}
        onEnroll={() =>
          setStatus.mutate({
            userId: row.userId,
            status: mentorshipStatus.value("enrolled"),
          })
        }
        onAward={() => award.mutate({ userId: row.userId, points: 5 })}
        onRemove={() =>
          setStatus.mutate({
            userId: row.userId,
            status: mentorshipStatus.value("withdrawn"),
          })
        }
      />
    );

  return (
    <>
      <ul className="grid gap-4 md:hidden">
        {rows.map((row) => (
          <li
            key={row.userId}
            className="border-navy-deep rounded-[1.125rem] border-2 bg-white p-5 transition"
          >
            <div className="flex items-start justify-between gap-3">
              <div className="min-w-0">
                <p className="text-navy-deep text-base font-extrabold">
                  {row.name ?? row.email}
                </p>
                <p className="text-ink-muted text-body-sm mt-0.5 break-all">
                  {row.email}
                </p>
              </div>
              <Badge
                variant={row.status === "enrolled" ? "default" : "secondary"}
                className={cn(
                  "font-semibold capitalize",
                  row.status === "enrolled" &&
                    "border-emerald-600/30 bg-emerald-600/15 text-emerald-800",
                )}
              >
                {row.status}
              </Badge>
            </div>
            <p className="text-ink-muted text-body-sm mt-2.5 font-medium capitalize">
              {row.role} ·{" "}
              <span className="text-navy-deep font-semibold tabular-nums">
                {row.points} pts
              </span>
            </p>
            {row.note && (
              <p className="text-ink-muted text-body-sm mt-1 italic">
                {row.note}
              </p>
            )}
            <div className="border-navy-deep mt-4 grid gap-3 border-t-2 pt-3">
              {picker(row)}
              {actions(row)}
            </div>
          </li>
        ))}
      </ul>

      <div className="hidden md:block">
        <div className="border-navy-deep overflow-hidden rounded-[1.125rem] border-2 bg-white">
          <Table label="SASE KIN">
            <TableCaption className="sr-only">SASE KIN roster</TableCaption>
            <TableHeader>
              <TableRow>
                <TableHead>Member</TableHead>
                <TableHead>Role</TableHead>
                <TableHead>Status</TableHead>
                <TableHead>Group</TableHead>
                <TableHead>Points</TableHead>
                <TableHead className="text-right">
                  <span className="sr-only">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((row) => (
                <TableRow key={row.userId}>
                  <TableCell className="py-4 whitespace-normal">
                    <p className="text-navy-deep font-semibold">
                      {row.name ?? row.email}
                    </p>
                    <p className="text-ink-muted text-body-sm mt-0.5">
                      {row.email}
                    </p>
                    {row.note && (
                      <p className="text-ink-muted text-body-sm mt-1 italic">
                        {row.note}
                      </p>
                    )}
                  </TableCell>
                  <TableCell className="text-navy-deep font-medium capitalize">
                    {row.role}
                  </TableCell>
                  <TableCell>
                    <Badge
                      variant={
                        row.status === "enrolled" ? "default" : "secondary"
                      }
                      className={cn(
                        "font-semibold capitalize",
                        row.status === "enrolled" &&
                          "border-emerald-600/30 bg-emerald-600/15 text-emerald-800",
                      )}
                    >
                      {row.status}
                    </Badge>
                  </TableCell>
                  <TableCell>{picker(row)}</TableCell>
                  <TableCell className="text-navy-deep font-bold tabular-nums">
                    {row.points}
                  </TableCell>
                  <TableCell>{actions(row)}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      </div>
    </>
  );
}
