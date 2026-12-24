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

/**
 * Meeting schedule is announced week-to-week on the chapter feeds — the
 * public site does not publish a fixed day/time, so neither do we.
 */
export const meeting = {
  cadence: "During the semester",
  /** One-sentence version for prose. */
  summary: "Day, time, and room go out on Instagram and Discord each week.",
} as const;

export const missionPillars = [
  {
    icon: "cap",
    title: "Prepare",
    body: "Prepare Asian heritage scientists and engineers for success in the global business world through technical, professional, and leadership development.",
    line: "Technical, professional, and leadership development.",
  },
  {
    icon: "globe",
    title: "Celebrate",
    body: "Celebrate diversity on campus and in the workplace, and build a community where students of every background belong.",
    line: "Diversity on campus and in the workplace.",
  },
  {
    icon: "handshake",
    title: "Contribute",
    body: "Contribute to the Georgia Tech and greater Atlanta communities through outreach, service, and STEM education for the next generation.",
    line: "Outreach, service, and STEM education.",
  },
] as const;

/** `body` is the home page's card, `detail` is /programs. */
export const programs = [
  {
    slug: "professional-development",
    icon: "briefcase",
    title: "Professional Development",
    body: "Resume reviews, mock interviews, and recruiter info sessions.",
    detail:
      "Workshops run in the first half of fall: resume line edits with industry mentors, behavioral and technical mock interviews, and closed info sessions hosted by partner companies. Bring a resume draft in any state; no internship needed.",
  },
  {
    slug: "mentorship",
    icon: "compass",
    title: "SASE KIN",
    body: "Small kin groups, new every semester.",
    detail:
      "Sign up in the member portal as a mentor or mentee. Groups of underclassmen and upperclassmen, some with an alum in industry, are new every semester and set their own meeting times.",
  },
  {
    slug: "technical-projects",
    icon: "terminal",
    title: "Technical Projects",
    body: "Team projects in software, hardware, and data.",
    detail:
      "Teams of four to six pick a software, hardware, or data project in the first weeks and finish it by the end-of-year showcase. Beginners work with experienced members.",
  },
  {
    slug: "community-service",
    icon: "heart",
    title: "Community Service",
    body: "K-12 STEM outreach and local volunteering.",
    detail:
      "Hands-on STEM outreach for Atlanta-area K-12 students and volunteer days at local nonprofits. Sessions are short, and you can come to just one.",
  },
  {
    slug: "socials",
    icon: "cup",
    title: "Socials",
    body: "Boba runs, game nights, and intramural sports.",
    detail:
      "Boba runs after class, game nights, and intramural teams. No sign-up or experience needed.",
  },
  {
    slug: "conferences",
    icon: "trophy",
    title: "Conferences",
    body: "SASE national and regional conferences.",
    detail:
      "Delegations go to the SASE National Convention and the Southeast Regional Conference for the career fair and workshops. The board announces travel and any cost help each semester.",
  },
] as const;

/**
 * Answers the question a hesitant first-year actually has, which is not "what
 * is SASE" but "what happens if I show up". Every step below is drawn from a
 * real program above — nothing here promises anything the chapter does not run.
 */
export const firstMonth = [
  { when: "Week one", title: "Go to a general body meeting" },
  { when: "Week two", title: "Join a SASE KIN group" },
  { when: "Week three", title: "Join a project, service day, or boba run" },
  { when: "Week four", title: "Bring a draft resume to the workshop" },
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
