"use client";

import { MentorshipService } from "@buzz/contract/gen/buzz/v1/mentorship_pb";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useState } from "react";
import { toast } from "sonner";

import { QueryError } from "~/app/portal/_components/query-error";
import { Action } from "~/app/portal/_components/controls";
import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import { MoreActions } from "~/app/portal/_components/more-actions";
import { EmptyState } from "~/app/portal/_components/portal-ui";
import { ruledList, sectionTitle } from "~/app/portal/_components/styles";
import { seatsLabel } from "~/app/portal/(member)/mentorship/kin-groups";
import { Badge } from "~/components/ui/badge";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "~/components/ui/dialog";
import { Input } from "~/components/ui/input";
import { Label } from "~/components/ui/label";
import { Skeleton } from "~/components/ui/skeleton";
import { Textarea } from "~/components/ui/textarea";
import { previousSemester, semesterLabel } from "~/lib/terms";
import { cn } from "~/lib/utils";
import { errorText, isOutOfDate, isRefused } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import { toGroups, type Group } from "~/rpc/mentorship";

const text = (value: FormDataEntryValue | null) =>
  typeof value === "string" ? value.trim() : "";

/** A group as the edit form loads it and saves it. */
const formOf = (group: Group) => ({
  name: group.name,
  description: group.description ?? undefined,
  capacity: group.capacity ?? undefined,
  isOpen: group.isOpen,
});

function useRefresh() {
  const invalidate = useInvalidate();
  return () =>
    invalidate(MentorshipService.method.groups, MentorshipService.method.list);
}

function GroupForm({ group, onDone }: { group?: Group; onDone: () => void }) {
  const refresh = useRefresh();
  // The group as the form opened. The inputs keep it when a refetch brings
  // another officer's change.
  const [opened] = useState(group);
  // What was sent from here: any of it may be saved with the answer lost.
  const [sent, setSent] = useState<ReturnType<typeof formOf>[]>([]);
  const create = useMutation(MentorshipService.method.createGroup, {
    onSuccess: async () => {
      toast.success("Group created.");
      await refresh();
      onDone();
    },
    onError: (error) => toast.error(errorText(error)),
  });
  const update = useMutation(MentorshipService.method.updateGroup, {
    onSuccess: async () => {
      toast.success("Changes saved.");
      await refresh();
      onDone();
    },
    onError: async (error) => {
      toast.error(errorText(error));
      // Theirs, for opening it again, or this save when only the answer was
      // lost.
      if (isOutOfDate(error)) await refresh();
    },
  });
  const pending = create.isPending || update.isPending;

  return (
    <form
      className="grid gap-5"
      onSubmit={(event) => {
        event.preventDefault();
        const data = new FormData(event.currentTarget);
        const capacity = text(data.get("capacity"));
        const values = {
          name: text(data.get("name")),
          description: text(data.get("description")) || undefined,
          capacity: capacity ? Number(capacity) : undefined,
          isOpen: data.get("isOpen") === "on",
        };
        if (!group || !opened) {
          create.mutate(values);
          return;
        }
        // An earlier send that the group now holds is where this one starts.
        const held = JSON.stringify(formOf(group));
        const landed = sent.find((one) => JSON.stringify(one) === held);
        setSent([...sent, values]);
        update.mutate({
          ...values,
          id: group.id,
          opened: landed ?? formOf(opened),
        });
      }}
    >
      <div className="grid gap-2">
        <Label htmlFor="kin-name">Group name</Label>
        <Input
          id="kin-name"
          name="name"
          required
          maxLength={80}
          defaultValue={opened?.name ?? ""}
          className="text-base"
        />
      </div>
      <div className="grid gap-2">
        <Label htmlFor="kin-description">Description</Label>
        <Textarea
          id="kin-description"
          name="description"
          rows={3}
          maxLength={600}
          defaultValue={opened?.description ?? ""}
          placeholder="Who it's for, when it meets"
          className="text-base"
        />
      </div>
      <div className="grid gap-2">
        <Label htmlFor="kin-capacity">Seats (blank for no limit)</Label>
        <Input
          id="kin-capacity"
          name="capacity"
          type="number"
          min={1}
          max={100}
          defaultValue={opened?.capacity ?? ""}
          className="text-base tabular-nums"
        />
      </div>
      <label className="flex items-center gap-3">
        <input
          type="checkbox"
          name="isOpen"
          defaultChecked={opened?.isOpen ?? true}
          className="accent-navy size-4"
        />
        <span className="text-body-sm">
          Open: members can join on their own
        </span>
      </label>
      <DialogFooter className="mt-2 gap-2 sm:gap-2">
        <DialogClose asChild>
          <Action tone="quiet" type="button">
            Cancel
          </Action>
        </DialogClose>
        <Action tone="primary" type="submit" disabled={pending}>
          {pending ? "Saving..." : group ? "Save changes" : "Create group"}
        </Action>
      </DialogFooter>
    </form>
  );
}

function GroupDialog({ group }: { group?: Group }) {
  const [open, setOpen] = useState(false);
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        {group ? (
          <Action tone="quiet" aria-label={`Edit ${group.name}`}>
            Edit
          </Action>
        ) : (
          <Action tone="primary">New kin group</Action>
        )}
      </DialogTrigger>
      <DialogContent
        // A stray click outside must not throw away a half-typed group.
        onInteractOutside={(outside) => outside.preventDefault()}
        className="max-h-[85dvh] overflow-y-auto"
      >
        <DialogHeader>
          <DialogTitle>
            {group ? `Edit ${group.name}` : "New group"}
          </DialogTitle>
          <DialogDescription>
            Members see the name, description, seats, and mentor names.
          </DialogDescription>
        </DialogHeader>
        <GroupForm group={group} onDone={() => setOpen(false)} />
      </DialogContent>
    </Dialog>
  );
}

function DeleteGroup({ group }: { group: Group }) {
  const refresh = useRefresh();
  const remove = useMutation(MentorshipService.method.deleteGroup, {
    onSuccess: async () => {
      toast.success("Group deleted.");
      await refresh();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  return (
    <ConfirmDialog
      title={`Delete ${group.name}?`}
      body={
        group.memberCount > 0
          ? `${group.memberCount} ${group.memberCount === 1 ? "member goes" : "members go"} back to signed up. Their KIN points stay.`
          : "Nobody is in this group."
      }
      action="Delete group"
      danger
      onConfirm={() => remove.mutate({ id: group.id })}
    >
      <Action
        tone="danger"
        disabled={remove.isPending}
        aria-label={`Delete ${group.name}`}
      >
        Delete
      </Action>
    </ConfirmDialog>
  );
}

export function KinGroupManager({
  semester,
  readOnly,
}: {
  semester: string;
  readOnly: boolean;
}) {
  const refresh = useRefresh();
  const groups = useQuery(
    MentorshipService.method.groups,
    { semester },
    { select: toGroups },
  );
  const award = useMutation(MentorshipService.method.awardGroupPoints, {
    onSuccess: async ({ awarded }) => {
      toast.success(
        `+5 to ${awarded} ${awarded === 1 ? "member" : "members"}.`,
      );
      await refresh();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const carry = useMutation(MentorshipService.method.carryForwardGroups, {
    onSuccess: async ({ created, skipped, from }) => {
      toast.success(
        created === 0
          ? skipped === 0
            ? `${semesterLabel(from)} has no groups to copy.`
            : "Every group is already here."
          : `Copied ${created} ${created === 1 ? "group" : "groups"} from ${semesterLabel(from)}${skipped > 0 ? `, ${skipped} already here` : ""}.`,
      );
      await refresh();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  if (groups.isPending) {
    return <Skeleton className="h-24 w-full rounded" />;
  }
  if (groups.data === undefined || isRefused(groups.error)) {
    return <QueryError query={groups} variant="card" />;
  }

  const all = groups.data;

  return (
    <section aria-labelledby="kin-groups-admin">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 id="kin-groups-admin" className={sectionTitle}>
          Groups
        </h2>
        {!readOnly && (
          <div className="flex flex-wrap gap-2">
            <ConfirmDialog
              title={`Copy groups from ${semesterLabel(previousSemester(semester))}?`}
              body="Copies names, descriptions and seats. Members join again. Groups whose name is already here are skipped."
              action="Copy groups"
              onConfirm={() => carry.mutate({})}
            >
              <Action tone="quiet" disabled={carry.isPending}>
                {carry.isPending ? "Copying..." : "Copy last semester's groups"}
              </Action>
            </ConfirmDialog>
            <GroupDialog />
          </div>
        )}
      </div>

      {all.length === 0 ? (
        <div className="mt-3">
          <EmptyState
            title={
              readOnly
                ? `No groups in ${semesterLabel(semester)}`
                : "No groups yet"
            }
          />
        </div>
      ) : (
        <ul className={cn(ruledList, "@container mt-3")}>
          {all.map((group) => (
            <li
              key={group.id}
              className="grid gap-3 py-3 @2xl:grid-cols-[minmax(0,1fr)_15rem] @2xl:items-center"
            >
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2">
                  <p className="text-navy-deep text-[1.0625rem] font-extrabold break-words">
                    {group.name}
                  </p>
                  <Badge variant="secondary">
                    {group.isOpen ? "Open" : "Invite-only"}
                  </Badge>
                </div>
                {group.description && (
                  <p className="text-ink-muted text-sm">{group.description}</p>
                )}
                <p className="text-ink-muted text-sm">
                  {seatsLabel(group)},{" "}
                  <span className="text-navy-deep font-extrabold tabular-nums">
                    {group.points} pts
                  </span>
                </p>
                {group.mentors.length > 0 && (
                  <p className="text-ink-muted text-sm">
                    Mentors: {group.mentors.join(", ")}
                  </p>
                )}
              </div>
              {!readOnly && (
                <div>
                  <MoreActions
                    label={`More for ${group.name}`}
                    primary={
                      <ConfirmDialog
                        title={`Give everyone in ${group.name} 5 KIN points?`}
                        body={`Adds 5 points to ${group.memberCount === 1 ? "its 1 member" : `each of its ${group.memberCount} members`}. There is no undo.`}
                        action="Award points"
                        onConfirm={() =>
                          award.mutate({ groupId: group.id, points: 5 })
                        }
                      >
                        <Action
                          tone="primary"
                          disabled={award.isPending || group.memberCount === 0}
                          aria-label={`+5 whole group, ${group.name}`}
                          // Beside "More" on a 320px phone.
                          className="px-3"
                        >
                          +5 whole group
                        </Action>
                      </ConfirmDialog>
                    }
                  >
                    <GroupDialog group={group} />
                    <DeleteGroup group={group} />
                  </MoreActions>
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
