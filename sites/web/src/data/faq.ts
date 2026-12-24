/**
 * Answers for /faq, and the two the join page repeats. Every answer restates
 * copy that already ships on the site: the programs in `~/data/content`, the
 * join and contact pages, the portal's point tiers and the chapter inbox.
 * Nothing here is a new claim. Where the site has no answer (the weekly meeting
 * day, time and room) the question points at the events calendar instead of
 * guessing.
 *
 * Answers are plain strings because they are also the FAQPage JSON-LD text.
 */

import { mentorshipTiers, tiers } from "~/data/portal";
import { site } from "~/data/site";

type Faq = { id: string; q: string; a: string };

const ranks = tiers.map((tier) => `${tier.name} (${tier.min})`).join(", ");
const kinLevels = mentorshipTiers
  .map((tier) => `${tier.name} (${tier.min})`)
  .join(", ");

export const faqs = [
  {
    id: "join",
    q: "How do I join?",
    a: "Press Join SASE and sign in to the member portal. Then come to a general body meeting.",
  },
  {
    id: "cost",
    q: "Are there dues?",
    a: "No, there are no dues.",
  },
  {
    id: "heritage",
    q: "Do I have to be Asian to join?",
    a: "No. SASE is open to every Georgia Tech student.",
  },
  {
    id: "major",
    q: "Do I need a technical major?",
    a: "No. Our members study computer science, business, public policy, and more.",
  },
  {
    id: "mid-semester",
    q: "What if I join mid-semester?",
    a: "SASE KIN groups take members any time during the school year, and project teams have rolling spots most semesters.",
  },
  {
    id: "meetings",
    q: "When and where are the meetings?",
    a: "The events calendar lists what is coming up.",
  },
  {
    id: "bring",
    q: "What should I bring?",
    a: "Nothing is required, and you do not need to be a member. To check in, scan the QR code on the presentation screen with the member portal. For the resume workshop, bring a draft of your resume.",
  },
  {
    id: "points",
    q: "How do points work?",
    a: `Checking in at an event earns its points, and your total sets your rank. Ranks start at: ${ranks}. SASE KIN points have their own levels: ${kinLevels}.`,
  },
  {
    id: "sponsor",
    q: "How can my company sponsor the chapter?",
    a: `See the Sponsors page for tiers, or email ${site.email}.`,
  },
] as const satisfies readonly Faq[];

type FaqId = (typeof faqs)[number]["id"];

/** The answers for these ids, in the order given. */
export function faqsById(...ids: FaqId[]) {
  return ids.map((id) => faqs.find((faq) => faq.id === id)!);
}
