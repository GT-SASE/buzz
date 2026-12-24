/**
 * The default answers for /faq and the ones the join page repeats, until an
 * officer saves their own (data/site-content.ts). Every answer restates
 * copy that already ships on the site: `meeting` and the programs in
 * `~/data/content`, the join and contact pages, the portal's point tiers and
 * the chapter inbox. Nothing here is a new claim. Where the site has no answer
 * (the weekly meeting day, time and room) the question points at the feeds
 * instead of guessing.
 *
 * Answers are plain strings because they are also the FAQPage JSON-LD text.
 */

import { meeting } from "~/data/content";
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
    a: "Press Join SASE and sign in to the member portal. That makes you a member, and there is no application. Then come to a general body meeting and follow the chapter on Instagram, Discord, and Engage.",
  },
  {
    id: "cost",
    group: "joining",
    onJoin: false,
    q: "Are there dues?",
    a: "No, there are no dues. Membership is free, with no application and no major requirement. You earn points by checking in at events.",
  },
  {
    id: "heritage",
    group: "joining",
    onJoin: true,
    q: "Do I have to be Asian to join?",
    a: "No. SASE is open to every Georgia Tech student regardless of heritage, major, or year.",
  },
  {
    id: "major",
    group: "joining",
    onJoin: true,
    q: "Do I need a technical major?",
    a: "No. Our members study computer science, business, public policy, and more.",
  },
  {
    id: "mid-semester",
    group: "joining",
    onJoin: true,
    q: "What if I join mid-semester?",
    a: "You can still join. SASE KIN groups take members any time during the school year, and project teams have rolling spots most semesters.",
  },
  {
    id: "meetings",
    group: "chapter",
    onJoin: false,
    q: "When and where are the meetings?",
    a: `${meeting.summary} The events calendar lists what is coming up. Nothing is required to attend.`,
  },
  {
    id: "bring",
    group: "chapter",
    onJoin: false,
    q: "What should I bring?",
    a: "Nothing is required to attend a general body meeting, and you do not need to be a member to show up. To check in and earn the event's points, scan the QR code on the presentation screen with the member portal. For the resume workshop, bring a draft of your resume. A rough draft is fine.",
  },
  {
    id: "points",
    group: "chapter",
    onJoin: false,
    q: "How do points work?",
    a: `Each event is worth a set number of points, and checking in at the door earns them. Your total sets your rank. The number in brackets is the total where each rank starts: ${ranks}. SASE KIN points are counted on their own, with their own levels: ${kinLevels}.`,
  },
  {
    id: "digest",
    group: "chapter",
    onJoin: false,
    q: "How do I get the weekly digest?",
    a: `It is a weekly email of events, corporate info sessions, and internship postings. Email ${site.email} to be added, or sign up at any general body meeting.`,
  },
  {
    id: "sponsor",
    group: "chapter",
    onJoin: false,
    q: "How can my company sponsor the chapter?",
    a: `Sponsors can hold an info session or put their name on a signature event. The Sponsors page lists the tiers. Email ${site.email} and the officer who handles corporate relations will reply.`,
  },
] as const satisfies readonly FaqItem[];
