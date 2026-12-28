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
import { PageTitle } from "~/app/portal/_components/page-title";
import { page, ruledList } from "~/app/portal/_components/styles";
import { Button } from "~/components/ui/button";
import { Input } from "~/components/ui/input";
import { Label } from "~/components/ui/label";
import { Skeleton } from "~/components/ui/skeleton";
import { Textarea } from "~/components/ui/textarea";
import {
  committeeExpectations,
  committees,
  type PublicCommitteeId,
} from "~/data/committees";
import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import { statusLabel } from "~/app/portal/_lib/committee-status";
import { formatDate, formatDeadline } from "~/app/portal/_lib/format";
import { useWarnBeforeLeaving } from "~/app/portal/_lib/use-warn-before-leaving";
import { cn } from "~/lib/utils";
import { errorText, isUnauthenticated, violations } from "~/rpc/errors";
import { toMine } from "~/rpc/committee";
import { useInvalidate } from "~/rpc/invalidate";

type Mine = ReturnType<typeof toMine>;

/** `discordHref` is the invite officers edit, or "" for none. */
export function CommitteeApplyForm({ discordHref }: { discordHref: string }) {
  const mine = useQuery(CommitteeService.method.mine, {}, { select: toMine });

  if (mine.isPending) {
    return (
      <div aria-busy="true" aria-live="polite" className={page}>
        <span className="sr-only">Loading committee application.</span>
        <div aria-hidden="true" className="max-w-xl">
          <Skeleton className="h-9 w-56 rounded lg:h-12" />
          <Skeleton className="mt-6 h-24 w-full rounded" />
          <Skeleton className="mt-6 h-40 w-full rounded" />
        </div>
      </div>
    );
  }

  if (mine.data === undefined) {
    return <QueryError query={mine} className={page} />;
  }

  return (
    <>
      {/* Above the form, so what is typed can still be copied. */}
      {isUnauthenticated(mine.error) && (
        <QueryError query={mine} className={cn(page, "pb-0")} />
      )}
      <CommitteeApplyFields data={mine.data} discordHref={discordHref} />
    </>
  );
}

function CommitteeApplyFields({
  data,
  discordHref,
}: {
  data: Mine;
  discordHref: string;
}) {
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
  // An answer for a committee not picked is not kept, and what is kept is trimmed.
  const written = [
    [discordHandle, row?.discordHandle],
    [wantsEvents && eventsWhy, row?.eventsWhy],
    [wantsEvents && eventsCollabs, row?.eventsCollabs],
    [wantsMarketing && marketingWhy, row?.marketingWhy],
    [wantsMarketing && marketingConnections, row?.marketingConnections],
    [wantsTreasury && treasuryWhy, row?.treasuryWhy],
    [wantsWebsite && websiteWhy, row?.websiteWhy],
    [wantsWebsite && websiteLinks, row?.websiteLinks],
    [otherOrgs, row?.otherOrgs],
    [comments, row?.comments],
  ] as const;
  useWarnBeforeLeaving(
    canEdit &&
      written.some(([typed, kept]) => (typed || "").trim() !== (kept ?? "")),
  );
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
      <div className={page}>
        <PageTitle title="Not recruiting" />
      </div>
    );
  }

  return (
    <div className={page}>
      <PageTitle
        title={
          row && row.status !== "withdrawn"
            ? "Your application"
            : data.open
              ? "Apply to a committee"
              : "Committee applications"
        }
      />
      <div className="max-w-xl">
        <p className="text-ink-muted text-body-sm mt-2">
          {data.open
            ? `Closes ${formatDeadline(data.closesAt)}. We will reach out to schedule a call.`
            : `Closed ${formatDate(data.closesAt)}.`}
        </p>

        {row && (
          <div className="border-navy-deep bg-dino-pale mt-6 rounded border-2 p-4">
            {/* The box is pale blue, so a waiting status sits on white. */}
            <Badge
              variant={
                row.status === "accepted"
                  ? "default"
                  : row.status === "declined"
                    ? "destructive"
                    : "outline"
              }
              className={cn(
                row.status !== "accepted" &&
                  row.status !== "declined" &&
                  "border-navy-deep bg-white",
              )}
            >
              {statusLabel[row.status]}
            </Badge>
            <p className="text-ink-muted text-body-sm mt-3">
              Submitted {formatDate(row.submittedAt)}. Name and email come from
              your Google account.
            </p>
          </div>
        )}

        {locked && (
          <p className="text-ink-muted text-body-sm mt-8">
            {row.status === "interviewing" && "In review. "}
            Ask an officer for any changes.
          </p>
        )}

        <ul className={cn(ruledList, "text-ink-muted text-body-sm mt-6")}>
          {committeeExpectations.map((item) => (
            <li key={item} className="py-2">
              {item}
            </li>
          ))}
        </ul>

        {!canEdit && !row && discordHref && (
          <Button
            asChild
            variant="outline"
            className="mt-8 min-h-11 w-full sm:w-auto"
          >
            <a href={discordHref} target="_blank" rel="noopener noreferrer">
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
                className="mt-2 h-11 text-base"
              />
              {discordHref && (
                <a
                  href={discordHref}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="text-navy-deep text-body-sm mt-1.5 inline-flex min-h-11 items-center font-semibold underline underline-offset-4"
                >
                  Join the server
                  <span className="sr-only"> (opens in a new tab)</span>
                </a>
              )}
            </div>

            <fieldset
              aria-describedby={canEdit ? "committee-pick-hint" : undefined}
            >
              <legend className="text-body-sm text-navy-deep font-bold">
                Which committee(s)
              </legend>
              {canEdit && (
                <p
                  id="committee-pick-hint"
                  className="text-ink-muted text-body-sm mt-1"
                >
                  Choose at least one.
                </p>
              )}
              <div className={cn(ruledList, "mt-2")}>
                {shown.map((committee) => {
                  const [checked, onChange] = picks[committee.id];

                  return (
                    <label
                      key={committee.id}
                      className="has-[:checked]:bg-dino-pale has-[:focus-visible]:ring-navy hover:bg-cream has-[:checked]:hover:bg-dino-pale flex min-h-11 cursor-pointer gap-3 px-3 py-3 has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-inset"
                    >
                      <input
                        type="checkbox"
                        name="committees"
                        value={committee.id}
                        checked={checked}
                        disabled={!canEdit}
                        onChange={(event) => onChange(event.target.checked)}
                        className="accent-navy mt-1 size-4 shrink-0"
                      />
                      <span>
                        <span className="text-navy-deep block font-extrabold">
                          {committee.title}
                        </span>
                        <span className="text-ink-muted text-body-sm block">
                          {committee.blurb}
                        </span>
                      </span>
                    </label>
                  );
                })}
              </div>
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
                    className="mt-2 text-base"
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
                    className="mt-2 text-base"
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
                    className="mt-2 text-base"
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
                    className="mt-2 text-base"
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
                  className="mt-2 text-base"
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
                    className="mt-2 text-base"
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
                    className="mt-2 text-base"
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
                className="mt-2 text-base"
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
                className="mt-2 text-base"
              />
            </div>

            {apply.error && <ApplyProblems error={apply.error} />}

            {canEdit && !pickedCommittee && (
              <p
                id="committee-submit-hint"
                className="text-ink-muted text-body-sm"
              >
                Choose at least one committee.
              </p>
            )}

            {canEdit && (
              <SoftButton
                type="submit"
                disabled={apply.isPending || !pickedCommittee}
                aria-describedby={
                  !pickedCommittee ? "committee-submit-hint" : undefined
                }
                className="h-12 w-full sm:w-auto"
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
            body="You can submit again while applications are open."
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
    </div>
  );
}

/** Every rule the application broke, in the order the form asks for them. */
function ApplyProblems({ error }: { error: Error }) {
  const broken = violations(error);
  return (
    <Alert variant="destructive" role="alert">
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
