/**
 * Page content for SASE @ Georgia Tech.
 *
 * Static copy only. The calendar used to live here as a hardcoded array with
 * Intl formatters and a module-scope `Date.now()`; it now comes from the
 * database the officer tools write to, via `~/data/chapter-events`, so this
 * module is pure data again.
 *
 * Contact-facing facts are taken from the chapter's public
 * site (sites.gatech.edu/gtsase). Partners and the sponsorship packet live in `~/data/sponsors`.
 */

/** The home page's one line about the chapter. 2007 is the verified founding year. */
export const chapterLine =
  "Founded in 2007. Free to join, open to every major.";

/**
 * Meeting schedule is announced week-to-week on the chapter feeds — the
 * public site does not publish a fixed day/time, so neither do we.
 */
export const meeting = {
  cadence: "During the semester",
  day: "Announced on Instagram & Discord",
  time: "Posted with each meeting",
  location: "Room announced with each meeting",
  /** One-sentence version for prose. */
  summary:
    "General body meetings during the semester. Day, time, and room go out on Instagram and Discord each week.",
} as const;

/** Ribbon under the hero — what a member actually gets, in six words or less. */
export const marqueeItems = [
  "SASE KIN",
  "Recruiter resume workshops",
  "Technical project teams",
  "Game nights & socials",
  "National convention",
  "Any major, any year",
] as const;

export const missionPillars = [
  {
    icon: "cap",
    title: "Prepare",
    body: "Prepare Asian heritage scientists and engineers for success in the global business world through technical, professional, and leadership development.",
  },
  {
    icon: "globe",
    title: "Celebrate",
    body: "Celebrate diversity on campus and in the workplace, and build a community where students of every background belong.",
  },
  {
    icon: "handshake",
    title: "Contribute",
    body: "Contribute to the Georgia Tech and greater Atlanta communities through outreach, service, and STEM education for the next generation.",
  },
] as const;

export const programs = [
  {
    slug: "professional-development",
    icon: "briefcase",
    title: "Professional Development",
    body: "Resume reviews, mock interviews, and info sessions with recruiters from our corporate partners.",
    detail:
      "Recruiting season workshops run in the first half of the fall semester: resume line edits with industry mentors, behavioral and technical mock interviews, and closed info sessions hosted by partner companies. Bring a resume draft in any state. You do not need to have had an internship.",
  },
  {
    slug: "mentorship",
    icon: "compass",
    title: "SASE KIN",
    body: "Small kin groups of underclassmen and upperclassmen, new every semester.",
    detail:
      "Sign up in the member portal as a mentor or mentee, then join a SASE KIN group: a small group of underclassmen and upperclassmen, some with an alum in industry. Groups are new every semester, and each one decides when to meet.",
  },
  {
    slug: "technical-projects",
    icon: "terminal",
    title: "Technical Projects",
    body: "Semester-long team projects in software, hardware, and data, built and demoed at the end-of-year showcase.",
    detail:
      "Teams of four to six pick a project in the first weeks of the semester and finish it by the showcase. Past tracks have covered web and mobile software, embedded hardware, and data analysis. Beginners work with experienced members. You finish with a project you can talk about in an interview.",
  },
  {
    slug: "community-service",
    icon: "heart",
    title: "Community Service",
    body: "STEM outreach with Atlanta-area K-12 students and volunteering with local nonprofits.",
    detail:
      "We run hands-on STEM outreach for Atlanta-area K-12 students and regular volunteer days at local nonprofits. Sessions are short, and you can come to just one.",
  },
  {
    slug: "socials",
    icon: "cup",
    title: "Socials",
    body: "Boba runs, game nights, and intramural sports throughout the semester.",
    detail:
      "Boba runs after class, game nights, and intramural teams. You do not need to sign up or have any experience.",
  },
  {
    slug: "conferences",
    icon: "trophy",
    title: "Conferences",
    body: "Chapter delegations to the SASE National Convention and the Southeast Regional Conference.",
    detail:
      "The chapter sends delegations to the SASE National Convention and the Southeast Regional Conference, which have a career fair and technical and leadership workshops. The board announces travel details, and any help the chapter can offer with cost, each semester.",
  },
] as const;

/**
 * Answers the question a hesitant first-year actually has, which is not "what
 * is SASE" but "what happens if I show up". Every step below is drawn from a
 * real program above — nothing here promises anything the chapter does not run.
 */
export const firstMonth = [
  {
    when: "Week one",
    title: "Go to a general body meeting",
    body: "There is no application and nothing to pay.",
  },
  {
    when: "Week two",
    title: "Join a SASE KIN group",
    body: "Sign up in the member portal and pick a small group of underclassmen and upperclassmen to meet with this semester.",
  },
  {
    when: "Week three",
    title: "Join one activity",
    body: "A project team, a service day, an intramural team, or a boba run.",
  },
  {
    when: "Week four",
    title: "Bring a draft resume",
    body: "Recruiters and alumni edit it line by line at the workshop. You do not need to have had an internship.",
  },
] as const;

export type BoardMember = {
  /** Omitted while the seat is unannounced — render the role on its own. */
  name?: string;
  role: string;
  major?: string;
  /** Per-role aliases when the chapter creates them. */
  email?: string;
  /**
   * A headshot the officer sent in, saved under public/board/, e.g.
   * "/board/alex-liu.jpg". Without one the board shows their initials.
   */
  photo?: string;
};

/** 2026–2027 executive board. Co-roles share a title; the UI keys rows by name. */
export const board: BoardMember[] = [
  {
    name: "Alex Liu",
    role: "President",
    major: "B.S. Computer Science 2027",
  },
  {
    name: "Aamogh Sawant",
    role: "Internal Vice President",
    major: "B.S. Computer Science 2027",
  },
  {
    name: "Nathan Pothuganti",
    role: "External Vice President",
    major: "B.S. Computer Science 2028",
  },
  { name: "Karthik", role: "Secretary" },
  { name: "Kyle", role: "Treasurer" },
  { name: "Arianna", role: "Events Director" },
  { name: "Adithya", role: "Events Director" },
  { name: "Akhilesh", role: "Events Director" },
  {
    name: "Tiffany Jia",
    role: "Marketing Director",
    major: "B.S. Computational Media 2027",
  },
];

type SponsorTier = {
  tier: string;
  amount: string;
  perks: string[];
};

export const sponsorTiers: SponsorTier[] = [
  {
    tier: "Buzz",
    amount: "$5,000+",
    perks: [
      "Exclusive company info session and dinner",
      "Logo on chapter apparel and banner",
      "Priority access to the member resume book",
      "Named sponsor of a signature event",
    ],
  },
  {
    tier: "Gold",
    amount: "$2,500",
    perks: [
      "Company info session or technical workshop",
      "Logo on website and event slides",
      "Access to the member resume book",
    ],
  },
  {
    tier: "White",
    amount: "$1,000",
    perks: [
      "Logo on website",
      "Recruiting posts to our members",
      "Resume book access",
    ],
  },
];
