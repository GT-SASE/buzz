/**
 * Committee recruiting copy.
 *
 * Public pages import this. Whether recruiting is open, and until when, is
 * set by officers in the portal and read from `committee-recruiting.ts`.
 * Interview prompts live in `committee-interviews.ts` and must stay off the
 * marketing bundle.
 */
export const committeeDiscordHref = "https://discord.gg/CsZAfd37zS";

export const committeeExpectations = [
  "Bi-monthly meetings",
  "Plan one full event with the rest of the committee",
  "Use Discord as the main channel and reply within 48 hours",
  "Attend at least two events or hangouts each month (flexible with notice)",
  "About 2 to 4 hours a week",
] as const;

export const committees = [
  {
    id: "events" as const,
    title: "Events Committee",
    blurb: "Plan and run chapter events with the Events Directors.",
    responsibilities: [
      "Room booking",
      "Activity planning",
      "Filling out budget sheets",
      "Managing Engage",
    ],
  },
  {
    id: "marketing" as const,
    title: "Marketing Committee",
    blurb:
      "Connect with other classes and clubs and spread the word about SASE.",
    responsibilities: [
      "Graphic design",
      "Posting on Discord and Instagram",
      "Outreach with other student organizations",
    ],
  },
  {
    id: "treasury" as const,
    title: "Treasury Committee",
    blurb:
      "Help the Treasurer with SGA bills, the yearly budget, and fundraisers.",
    responsibilities: [
      "Managing SGA bill requests",
      "Meeting with the accountant to purchase materials and food",
      "Planning the SASE budget",
    ],
  },
  {
    id: "website" as const,
    title: "Website Team",
    blurb:
      "Build and run this site and Buzz, the member portal. Any experience level.",
    responsibilities: [
      "Shipping features officers and members ask for",
      "Fixing bugs and reviewing each other's code",
      "Keeping the event calendar and pages up to date",
    ],
  },
] as const;

export type PublicCommitteeId = (typeof committees)[number]["id"];

export function selectedCommitteeIds(row: {
  wantsEvents: boolean;
  wantsMarketing: boolean;
  wantsTreasury: boolean;
  wantsWebsite: boolean;
}): PublicCommitteeId[] {
  const ids: PublicCommitteeId[] = [];
  if (row.wantsEvents) ids.push("events");
  if (row.wantsMarketing) ids.push("marketing");
  if (row.wantsTreasury) ids.push("treasury");
  if (row.wantsWebsite) ids.push("website");
  return ids;
}
