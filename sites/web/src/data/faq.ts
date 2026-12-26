/**
 * The default answers for /faq and the two the join page repeats, until an
 * officer saves their own (data/site-content.ts). Every answer restates copy
 * that already ships on the site: the programs in `~/data/content`, the join
 * and contact pages, the portal's point tiers and the chapter inbox. Nothing
 * here is a new claim. Where the site has no answer (the weekly meeting day,
 * time and room) the question points at the events calendar instead of
 * guessing.
 *
 * Answers are plain strings because they are also the FAQPage JSON-LD text.
 */

import { mentorshipTiers, tiers } from "~/data/portal";
import { site } from "~/data/site";
import type { FaqItem } from "~/lib/site-content";

const ranks = tiers.map((tier) => `${tier.name} (${tier.min})`).join(", ");
const kinLevels = mentorshipTiers
  .map((tier) => `${tier.name} (${tier.min})`)
  .join(", ");

export const faqs = [
  {
    id: "join",
    group: "joining",
    onJoin: false,
    q: "How do I join?",
    a: "Sign in to the member portal, then come to a general body meeting.",
  },
  {
    id: "cost",
    group: "joining",
    onJoin: false,
    q: "Are there dues?",
    a: "No dues. Membership is free.",
  },
  {
    id: "heritage",
    group: "joining",
    onJoin: true,
    q: "Do I have to be Asian to join?",
    a: "No. SASE is open to every Georgia Tech student.",
  },
  {
    id: "major",
    group: "joining",
    onJoin: false,
    q: "Do I need a technical major?",
    a: "No. Members also study business and public policy.",
  },
  {
    id: "mid-semester",
    group: "joining",
    onJoin: true,
    q: "What if I join mid-semester?",
    a: "SASE KIN groups take members all school year, and project teams have rolling spots most semesters.",
  },
  {
    id: "meetings",
    group: "chapter",
    onJoin: false,
    q: "When and where are the meetings?",
    a: "See the events calendar.",
  },
  {
    id: "bring",
    group: "chapter",
    onJoin: false,
    q: "What should I bring?",
    a: "Nothing, and you do not need to be a member. Scan the QR code on the screen to check in. For the resume workshop, bring a draft resume.",
  },
  {
    id: "points",
    group: "chapter",
    onJoin: false,
    q: "How do points work?",
    a: `Check in at an event to earn its points. Your total sets your rank: ${ranks}. SASE KIN points are separate: ${kinLevels}.`,
  },
  {
    id: "sponsor",
    group: "chapter",
    onJoin: false,
    q: "How can my company sponsor the chapter?",
    a: `See the Sponsors page for tiers, or email ${site.email}.`,
  },
] as const satisfies readonly FaqItem[];
