"use client";

import { CommitteeService } from "@buzz/contract/gen/buzz/v1/committee_pb";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useSearchParams } from "next/navigation";
import { useState } from "react";
import { toast } from "sonner";

import { QueryError } from "~/app/portal/_components/query-error";
import { Alert, AlertDescription } from "~/components/ui/alert";
import { Badge } from "~/components/ui/badge";
import { SoftButton } from "~/app/portal/_components/controls";
import { Button } from "~/components/ui/button";
import { Input } from "~/components/ui/input";
import { Label } from "~/components/ui/label";
import { Skeleton } from "~/components/ui/skeleton";
import { Textarea } from "~/components/ui/textarea";
import {
  committeeDiscordHref,
  committeeExpectations,
  committees,
  type PublicCommitteeId,
} from "~/data/committees";
import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import { statusLabel } from "~/app/portal/_lib/committee-status";
import { formatDate, formatDeadline } from "~/app/portal/_lib/format";
import { errorText, violations } from "~/rpc/errors";
import { toMine } from "~/rpc/committee";
import { useInvalidate } from "~/rpc/invalidate";

type Mine = ReturnType<typeof toMine>;

export function CommitteeApplyForm() {
  const mine = useQuery(CommitteeService.method.mine, {}, { select: toMine });

  if (mine.isPending) {
    return (
      <div
        aria-busy="true"
        aria-live="polite"
        className="mx-auto w-full max-w-lg px-5 py-10 sm:px-6 sm:py-14"
      >
        <span className="sr-only">Loading committee application.</span>
        <Skeleton className="h-4 w-24 rounded-full" />
        <Skeleton className="mt-3 h-10 w-64 rounded-lg" />
        <Skeleton className="mt-4 h-16 w-full rounded-lg" />
        <Skeleton className="mt-8 h-28 w-full rounded-lg" />
      </div>
    );
  }

  if (mine.error) {
    return <QueryError query={mine} className="mx-auto max-w-lg px-5 py-10" />;
  }

  return <CommitteeApplyFields data={mine.data} />;
}

function CommitteeApplyFields({ data }: { data: Mine }) {
  const invalidate = useInvalidate();
  const preselect = useSearchParams().get("committee");
  const row = data.application;
  const locked =
    row?.status === "interviewing" ||
    row?.status === "accepted" ||
    row?.status === "declined";

  const [discordHandle, setDiscordHandle] = useState(row?.discordHandle ?? "");
  const [wantsEvents, setWantsEvents] = useState(row?.wantsEvents ?? false);
  const [wantsMarketing, setWantsMarketing] = useState(
    row?.wantsMarketing ?? false,
  );
  const [wantsTreasury, setWantsTreasury] = useState(
    row?.wantsTreasury ?? false,
  );
  const [eventsWhy, setEventsWhy] = useState(row?.eventsWhy ?? "");
  const [eventsCollabs, setEventsCollabs] = useState(row?.eventsCollabs ?? "");
  const [marketingWhy, setMarketingWhy] = useState(row?.marketingWhy ?? "");
  const [marketingConnections, setMarketingConnections] = useState(
    row?.marketingConnections ?? "",
  );
  const [treasuryWhy, setTreasuryWhy] = useState(row?.treasuryWhy ?? "");
  const [wantsWebsite, setWantsWebsite] = useState(
    row?.wantsWebsite ??
      (preselect === "website" && data.committees.includes("website")),
  );
  const [websiteWhy, setWebsiteWhy] = useState(row?.websiteWhy ?? "");
  const [websiteLinks, setWebsiteLinks] = useState(row?.websiteLinks ?? "");
  const [otherOrgs, setOtherOrgs] = useState(row?.otherOrgs ?? "");
  const [comments, setComments] = useState(row?.comments ?? "");
  const pickedCommittee =
    wantsEvents || wantsMarketing || wantsTreasury || wantsWebsite;
  const picks: Record<
    PublicCommitteeId,
    readonly [boolean, (value: boolean) => void]
  > = {
    events: [wantsEvents, setWantsEvents],
    marketing: [wantsMarketing, setWantsMarketing],
    treasury: [wantsTreasury, setWantsTreasury],
    website: [wantsWebsite, setWantsWebsite],
  };

  const apply = useMutation(CommitteeService.method.submit, {
    onSuccess: async () => {
      toast.success("Application saved.");
      await invalidate(CommitteeService.method.mine);
    },
  });
  const withdraw = useMutation(CommitteeService.method.withdraw, {
    onSuccess: async () => {
      toast.success("Application withdrawn.");
      await invalidate(CommitteeService.method.mine);
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const canEdit = data.open && !locked;
  const saved: Record<PublicCommitteeId, boolean | undefined> = {
    events: row?.wantsEvents,
    marketing: row?.wantsMarketing,
    treasury: row?.wantsTreasury,
    website: row?.wantsWebsite,
  };
  const offered = new Set(data.committees);
  const shown = committees.filter(
    (committee) => offered.has(committee.id) || saved[committee.id],
  );

  if (!data.cycle || !data.closesAt) {
    return (
      <div className="mx-auto w-full max-w-lg px-5 py-10 sm:px-6 sm:py-14">
        <p className="text-eyebrow tracking-caps text-gold-ink font-semibold uppercase">
          {data.label}
        </p>
        <h1 className="font-display text-navy text-h2 mt-3 font-bold tracking-tight">
          Not recruiting right now.
        </h1>
        <p className="text-ink-muted text-body mt-4">
          Events, Marketing, Treasury and the website team recruit once a
          semester. Applications open here when the board announces them. Watch
          the Discord.
        </p>
      </div>
    );
  }

  return (
    <div className="mx-auto w-full max-w-lg px-5 py-10 sm:px-6 sm:py-14">
      <p className="text-eyebrow tracking-caps text-gold-ink font-semibold uppercase">
        {data.label}
      </p>
      <h1 className="font-display text-navy text-h2 mt-3 font-bold tracking-tight">
        {data.open ? "Apply to a committee." : "Committee applications."}
      </h1>
      <p className="text-ink-muted text-body mt-4">
        Membership stays free and open. This is only for{" "}
        {shown.map((committee) => committee.title).join(", ")}.{" "}
        {data.open
          ? `Closes ${formatDeadline(data.closesAt)}. We will reach out afterwards to schedule a call.`
          : "Recruiting for this cycle is over."}
      </p>

      {row && (
        <div className="border-hairline bg-cream mt-8 rounded-lg border px-5 py-5">
          <Badge
            variant={
              row.status === "accepted"
                ? "default"
                : row.status === "declined"
                  ? "destructive"
                  : "secondary"
            }
          >
            {statusLabel[row.status]}
          </Badge>
          <p className="text-ink-muted text-body-sm mt-3">
            Saved {formatDate(row.submittedAt)}. Name and email come from the
            Google account you signed in with.
          </p>
        </div>
      )}

      {!data.open && (
        <p className="text-ink-muted text-body-sm mt-8">
          This cycle closed {formatDate(data.closesAt)}.{" "}
          {row
            ? "Your answers are still on file."
            : "The next recruiting cycle will open here."}
        </p>
      )}

      {locked && (
        <p className="text-ink-muted text-body-sm mt-8">
          An officer has this in review. If something should change, ask them.
          You cannot edit from here once a callback is underway.
        </p>
      )}

      <ul className="text-ink-muted text-body-sm mt-8 grid gap-2">
        {committeeExpectations.map((item) => (
          <li key={item} className="flex gap-3">
            <span
              aria-hidden="true"
              className="bg-gold-bright mt-1.5 size-1.5 shrink-0 rounded-full"
            />
            <span>{item}</span>
          </li>
        ))}
      </ul>

      {!canEdit && !row && (
        <Button
          asChild
          variant="outline"
          className="mt-8 min-h-11 w-full sm:w-auto"
        >
          <a
            href={committeeDiscordHref}
            target="_blank"
            rel="noopener noreferrer"
          >
            Join the SASE Discord
            <span className="sr-only"> (opens in a new tab)</span>
          </a>
        </Button>
      )}

      {(canEdit || row) && (
        <form
          className="mt-8 grid gap-6"
          onSubmit={(event) => {
            event.preventDefault();
            apply.mutate({
              discordHandle,
              wantsEvents,
              wantsMarketing,
              wantsTreasury,
              wantsWebsite,
              eventsWhy,
              eventsCollabs,
              marketingWhy,
              marketingConnections,
              treasuryWhy,
              websiteWhy,
              websiteLinks,
              otherOrgs,
              comments,
            });
          }}
        >
          <div>
            <Label htmlFor="committee-discord">Discord handle</Label>
            <Input
              id="committee-discord"
              value={discordHandle}
              onChange={(event) => setDiscordHandle(event.target.value)}
              required
              maxLength={80}
              disabled={!canEdit}
              placeholder="name or name#0000"
              autoCapitalize="none"
              autoCorrect="off"
              spellCheck={false}
              autoComplete="off"
              enterKeyHint="next"
              className="border-hairline mt-2 h-11 text-base"
            />
            <p className="text-ink-muted text-body-sm mt-1.5">
              We will use a Discord channel for the committee.{" "}
              <a
                href={committeeDiscordHref}
                target="_blank"
                rel="noopener noreferrer"
                className="text-navy decoration-gold py-3 font-semibold underline decoration-2 underline-offset-4"
              >
                Join the server
                <span className="sr-only"> (opens in a new tab)</span>
              </a>
              .
            </p>
          </div>

          <fieldset
            className="grid gap-3"
            aria-describedby={canEdit ? "committee-pick-hint" : undefined}
          >
            <legend className="text-eyebrow tracking-caps text-ink-muted font-semibold uppercase">
              Which committee(s)
            </legend>
            {canEdit && (
              <p
                id="committee-pick-hint"
                className="text-ink-muted text-body-sm"
              >
                Choose at least one. You can apply to more than one.
              </p>
            )}
            {shown.map((committee) => {
              const [checked, onChange] = picks[committee.id];

              return (
                <label
                  key={committee.id}
                  className="border-hairline has-[:checked]:border-navy has-[:checked]:bg-navy has-[:focus-visible]:ring-navy group flex min-h-11 cursor-pointer gap-3 rounded-lg border p-4 transition has-[:focus-visible]:ring-2"
                >
                  <input
                    type="checkbox"
                    name="committees"
                    value={committee.id}
                    checked={checked}
                    disabled={!canEdit}
                    onChange={(event) => onChange(event.target.checked)}
                    className="mt-1 size-4 shrink-0 accent-white"
                  />
                  <span>
                    <span className="text-navy block font-semibold group-has-[:checked]:text-white">
                      {committee.title}
                    </span>
                    <span className="text-ink-muted text-body-sm mt-1 block group-has-[:checked]:text-white/80">
                      {committee.blurb}
                    </span>
                  </span>
                </label>
              );
            })}
          </fieldset>

          {wantsEvents && (
            <>
              <div>
                <Label htmlFor="events-why">
                  Why Events, and what would you run?
                </Label>
                <Textarea
                  id="events-why"
                  value={eventsWhy}
                  onChange={(event) => setEventsWhy(event.target.value)}
                  required
                  maxLength={2000}
                  rows={5}
                  disabled={!canEdit}
                  className="border-hairline mt-2 text-base"
                />
              </div>
              <div>
                <Label htmlFor="events-collabs">
                  Clubs you would like to collaborate with
                </Label>
                <Textarea
                  id="events-collabs"
                  value={eventsCollabs}
                  onChange={(event) => setEventsCollabs(event.target.value)}
                  maxLength={1000}
                  rows={3}
                  disabled={!canEdit}
                  className="border-hairline mt-2 text-base"
                />
              </div>
            </>
          )}

          {wantsMarketing && (
            <>
              <div>
                <Label htmlFor="marketing-why">Why Marketing?</Label>
                <Textarea
                  id="marketing-why"
                  value={marketingWhy}
                  onChange={(event) => setMarketingWhy(event.target.value)}
                  required
                  maxLength={2000}
                  rows={5}
                  disabled={!canEdit}
                  className="border-hairline mt-2 text-base"
                />
              </div>
              <div>
                <Label htmlFor="marketing-connections">
                  Classes, clubs, or orgs you can advertise SASE or National
                  Conference to
                </Label>
                <Textarea
                  id="marketing-connections"
                  value={marketingConnections}
                  onChange={(event) =>
                    setMarketingConnections(event.target.value)
                  }
                  maxLength={1000}
                  rows={3}
                  disabled={!canEdit}
                  className="border-hairline mt-2 text-base"
                />
              </div>
            </>
          )}

          {wantsTreasury && (
            <div>
              <Label htmlFor="treasury-why">Why Treasury?</Label>
              <Textarea
                id="treasury-why"
                value={treasuryWhy}
                onChange={(event) => setTreasuryWhy(event.target.value)}
                required
                maxLength={2000}
                rows={5}
                disabled={!canEdit}
                className="border-hairline mt-2 text-base"
              />
            </div>
          )}

          {wantsWebsite && (
            <>
              <div>
                <Label htmlFor="website-why">Why the website team?</Label>
                <Textarea
                  id="website-why"
                  value={websiteWhy}
                  onChange={(event) => setWebsiteWhy(event.target.value)}
                  required
                  maxLength={2000}
                  rows={5}
                  disabled={!canEdit}
                  className="border-hairline mt-2 text-base"
                />
              </div>
              <div>
                <Label htmlFor="website-links">
                  Anything you have built (optional)
                </Label>
                <Textarea
                  id="website-links"
                  value={websiteLinks}
                  onChange={(event) => setWebsiteLinks(event.target.value)}
                  maxLength={1000}
                  rows={2}
                  disabled={!canEdit}
                  placeholder="GitHub, a portfolio, a class project"
                  className="border-hairline mt-2 text-base"
                />
              </div>
            </>
          )}

          <div>
            <Label htmlFor="other-orgs">
              What other orgs will you be in this year?
            </Label>
            <Textarea
              id="other-orgs"
              value={otherOrgs}
              onChange={(event) => setOtherOrgs(event.target.value)}
              maxLength={1000}
              rows={3}
              disabled={!canEdit}
              className="border-hairline mt-2 text-base"
            />
          </div>

          <div>
            <Label htmlFor="committee-comments">Anything else</Label>
            <Textarea
              id="committee-comments"
              value={comments}
              onChange={(event) => setComments(event.target.value)}
              maxLength={1000}
              rows={3}
              disabled={!canEdit}
              className="border-hairline mt-2 text-base"
            />
          </div>

          {apply.error && <ApplyProblems error={apply.error} />}

          {canEdit && !pickedCommittee && (
            <p
              id="committee-submit-hint"
              className="text-ink-muted text-body-sm"
            >
              Choose at least one committee to submit.
            </p>
          )}

          {canEdit && (
            <SoftButton
              type="submit"
              disabled={apply.isPending || !pickedCommittee}
              aria-describedby={
                !pickedCommittee ? "committee-submit-hint" : undefined
              }
              className="bg-navy hover:bg-navy-deep h-12 w-full rounded-md font-semibold text-white sm:w-auto"
            >
              {apply.isPending
                ? "Saving..."
                : row
                  ? "Update application"
                  : "Submit application"}
            </SoftButton>
          )}
        </form>
      )}

      {canEdit && row?.status === "submitted" && (
        <ConfirmDialog
          title="Withdraw your application?"
          body="Officers will no longer review it. You can submit again while applications are open."
          action="Withdraw"
          danger
          onConfirm={() => withdraw.mutate({})}
        >
          <SoftButton
            type="button"
            variant="ghost"
            disabled={withdraw.isPending}
            className="text-ink-muted mt-4 h-11 px-0"
          >
            {withdraw.isPending ? "Withdrawing..." : "Withdraw application"}
          </SoftButton>
        </ConfirmDialog>
      )}
    </div>
  );
}

/** Every rule the application broke, in the order the form asks for them. */
function ApplyProblems({ error }: { error: Error }) {
  const broken = violations(error);
  return (
    <Alert variant="destructive" className="border-hairline" role="alert">
      <AlertDescription>
        {broken.length > 1 ? (
          <ul className="grid gap-1">
            {broken.map((message) => (
              <li key={message}>{message}</li>
            ))}
          </ul>
        ) : (
          errorText(error)
        )}
      </AlertDescription>
    </Alert>
  );
}
