/**
 * The interior pages' pieces: the gold band they open with, their sections, the
 * gold band they close with, and the navy-edged cards and lists between. All
 * server markup.
 */

import { JumpLink } from "~/components/site/jump-link";
import { cn } from "~/lib/utils";

/** Sits on a hard navy shadow, lifts on hover and is pushed onto it on press. */
export const raised =
  "shadow-[4px_4px_0_var(--navy-deep)] transition-[translate,box-shadow] duration-150 hover:shadow-[7px_7px_0_var(--navy-deep)] active:shadow-none motion-safe:hover:-translate-x-0.5 motion-safe:hover:-translate-y-0.5 motion-safe:active:translate-x-1 motion-safe:active:translate-y-1 focus-visible:outline-[3px] focus-visible:outline-offset-4 focus-visible:outline-navy-deep";

/** A white navy-edged card. */
export const sheet =
  "border-navy-deep text-navy-deep rounded-[1.125rem] border-2 bg-white";
/** The one main card of a page, which also casts the hard shadow. */
export const mainSheet = `${sheet} shadow-[6px_6px_0_var(--navy-deep)] lg:shadow-[10px_10px_0_var(--navy-deep)]`;

/**
 * Every section heading: one step (`--heading-section`), made smaller only where
 * its `@container` is too narrow for it, such as the column beside a list. The
 * line height leaves room under a comma or a Q.
 */
export const posterHeading =
  "font-poster text-[length:clamp(1.875rem,13cqi,var(--heading-section))] leading-none break-words";

/** A text link inside a card or a band. */
export const inlineLink =
  "decoration-gold-bright hover:decoration-navy-deep active:text-navy rounded-sm font-bold underline decoration-[3px] underline-offset-4";

const eyebrowTones = {
  /** Default: kicker on paper or cream. */
  dark: { text: "text-navy/85", pip: "bg-gold-bright" },
  /** Gold made legible as text on light grounds (5.4:1). */
  gold: { text: "text-gold-ink", pip: "bg-gold" },
  /** Secondary kicker on light grounds — labels, not headings. */
  muted: { text: "text-ink-muted", pip: "bg-gold" },
  /** Neutral kicker on navy, where gold would over-emphasize. */
  onNavy: { text: "text-white/75", pip: "bg-gold-bright" },
} as const;

/** The one uppercase kicker on the site. */
export function Eyebrow({
  children,
  tone = "dark",
  rule = true,
  as: Tag = "p",
  className,
}: {
  children: React.ReactNode;
  tone?: keyof typeof eyebrowTones;
  rule?: boolean;
  as?: "p" | "dt";
  className?: string;
}) {
  const { text, pip } = eyebrowTones[tone];
  return (
    <Tag
      className={cn(
        "text-eyebrow tracking-masthead flex items-center gap-3 font-semibold uppercase",
        text,
        className,
      )}
    >
      {rule && (
        <span
          aria-hidden="true"
          className={cn("hex-face size-2 shrink-0", pip)}
        />
      )}
      {children}
    </Tag>
  );
}

export const band = "px-5 pt-9 pb-10 sm:px-6 lg:pt-14 lg:pb-14";
export const bandGrid =
  "max-w-content mx-auto grid gap-5 lg:grid-cols-[minmax(0,1fr)_25rem] lg:items-end lg:gap-12";

/** The gold band at the top of every interior page. One per page. */
export function PageHeader({
  title,
  body,
  above,
  actions,
  children,
  className,
}: {
  title: string;
  body?: string;
  /** Over the title: breadcrumbs. */
  above?: React.ReactNode;
  /** Under the body: jump links. */
  actions?: React.ReactNode;
  /** One navy-edged card or photo laid over the band's lower edge. */
  children?: React.ReactNode;
  className?: string;
}) {
  // Archivo's 900 capitals run to about 0.83em in a wide word (WOMEN), so
  // 118 / letters keeps the longest word inside its column. Longer titles also get a lower ceiling.
  // Not rounded down: a ten-letter word would set the title below the section headings on a phone.
  const longestWord = Math.max(
    ...title.split(/\s+/).map((word) => word.length),
  );
  const ceiling = title.length <= 12 ? 8.5 : title.length <= 30 ? 6.5 : 4.5;
  const aside = Boolean(body) || Boolean(actions);

  return (
    <>
      <header
        className={cn(
          "bg-gold-bright text-navy-deep",
          band,
          children && "pb-20 lg:pb-36",
          className,
        )}
      >
        <div className={cn(bandGrid, !aside && "lg:grid-cols-1")}>
          <div className="@container min-w-0">
            {above}
            <h1
              className="font-poster leading-none text-balance break-words"
              style={{
                fontSize: `clamp(1.25rem, ${(118 / longestWord).toFixed(1)}cqi, ${ceiling}rem)`,
              }}
            >
              {title}
            </h1>
          </div>
          {aside && (
            <div className="min-w-0">
              {body && (
                <p className="text-lead max-w-measure leading-normal break-words">
                  {body}
                </p>
              )}
              {actions}
            </div>
          )}
        </div>
      </header>
      {children && (
        <div className="relative px-5 sm:px-6">
          <div className="max-w-content mx-auto -mt-14 lg:-mt-24">
            {children}
          </div>
        </div>
      )}
    </>
  );
}

const sectionPadding = {
  sm: "py-8 sm:py-12 lg:py-14",
  md: "py-16 lg:py-24",
} as const;

const sectionTones = {
  paper: "",
  pale: "bg-dino-pale text-navy-deep",
} as const;

/**
 * A page division with a poster heading. With no title it is only a padding
 * wrapper, which the portal's admin pages use.
 */
export function Section({
  eyebrow,
  title,
  lead,
  children,
  className,
  id,
  size = "md",
  layout = "stack",
  tone = "paper",
}: {
  eyebrow?: string;
  title?: string;
  lead?: string;
  children: React.ReactNode;
  className?: string;
  id?: string;
  size?: keyof typeof sectionPadding;
  layout?: "stack" | "split";
  tone?: keyof typeof sectionTones;
}) {
  const split = layout === "split";
  // `??` here would let an empty-string eyebrow swallow a supplied title.
  const hasHeader = [eyebrow, title, lead].some(Boolean);

  const header = hasHeader ? (
    <div
      className={
        split
          ? "mb-8 sm:mb-10 lg:sticky lg:top-28 lg:mb-0 lg:self-start"
          : cn(
              "mb-10 grid gap-x-14 gap-y-4 lg:mb-12 lg:items-end",
              lead && "lg:grid-cols-[7fr_4fr]",
            )
      }
    >
      <div className="@container min-w-0">
        {eyebrow && (
          <p className="text-eyebrow tracking-masthead pb-3 font-bold uppercase">
            {eyebrow}
          </p>
        )}
        {title && <h2 className={posterHeading}>{title}</h2>}
      </div>
      {lead && (
        <p
          className={cn(
            "text-lead max-w-measure wrap-anywhere",
            split && "mt-4",
          )}
        >
          {lead}
        </p>
      )}
    </div>
  ) : null;

  return (
    <section
      id={id}
      data-tone={tone}
      className={cn(
        "px-5 sm:px-6",
        sectionPadding[size],
        sectionTones[tone],
        hasHeader && "text-navy-deep",
        className,
      )}
    >
      <div className="max-w-content mx-auto">
        {split ? (
          <div className="lg:grid lg:grid-cols-[minmax(0,22rem)_1fr] lg:gap-14">
            {header}
            <div>{children}</div>
          </div>
        ) : (
          <>
            {header}
            <div>{children}</div>
          </>
        )}
      </div>
    </section>
  );
}

/**
 * The gold band that ends a page and runs to the footer: it cancels the footer's
 * own top margin, and its bottom padding keeps the footer's dino clear of the
 * text. A button placed directly in it fills the width on a phone.
 */
export function ClosingBand({
  id,
  eyebrow,
  title,
  body,
  stacked = false,
  children,
}: {
  id?: string;
  eyebrow?: string;
  title: string;
  body?: string;
  /** Keeps the actions under the words, for more than one row of them. */
  stacked?: boolean;
  children: React.ReactNode;
}) {
  return (
    <section
      id={id}
      className="bg-gold-bright text-navy-deep -mb-20 px-5 pt-14 pb-24 sm:-mb-24 sm:px-6 sm:pb-28"
    >
      <div
        className={cn(
          "max-w-content mx-auto flex flex-col gap-8",
          !stacked && "xl:flex-row xl:items-end xl:justify-between",
        )}
      >
        <div>
          {eyebrow && (
            <p className="text-eyebrow tracking-masthead mb-3 font-bold uppercase">
              {eyebrow}
            </p>
          )}
          <h2 className="max-w-[30rem] text-[clamp(2rem,4vw,2.5rem)] leading-[1.05] font-black tracking-tight text-balance">
            {title}
          </h2>
          {body && <p className="text-lead max-w-measure mt-3">{body}</p>}
        </div>
        <div
          className={cn(
            "flex flex-col gap-3 sm:flex-row sm:flex-wrap [&>a]:w-full [&>a]:justify-center sm:[&>a]:w-auto",
            !stacked && "xl:shrink-0",
          )}
        >
          {children}
        </div>
      </div>
    </section>
  );
}

/** Short lines between navy rules. */
export function RuledList({
  items,
  className,
}: {
  items: readonly string[];
  className?: string;
}) {
  return (
    <ul role="list" className={cn("border-navy-deep border-b-2", className)}>
      {items.map((item) => (
        <li key={item} className="border-navy-deep border-t-2 py-3.5 font-bold">
          {item}
        </li>
      ))}
    </ul>
  );
}

/** Term and detail rows between navy rules. */
export function FactList({
  facts,
}: {
  facts: readonly { term: string; detail: React.ReactNode }[];
}) {
  return (
    <dl className="border-navy-deep border-b-2">
      {facts.map(({ term, detail }) => (
        <div
          key={term}
          className="border-navy-deep grid gap-1 border-t-2 py-4 sm:grid-cols-[5.5rem_1fr] sm:gap-5"
        >
          <dt className="text-eyebrow tracking-caps pt-1 font-bold uppercase">
            {term}
          </dt>
          <dd className="text-body font-semibold wrap-anywhere">{detail}</dd>
        </div>
      ))}
    </dl>
  );
}

/** A small link in a row of them. Flat: the hard shadow is for cards and tickets. */
export const chip =
  "border-navy-deep text-navy-deep text-body-sm hover:bg-dino-pale active:bg-dino-pale inline-flex min-h-11 shrink-0 items-center rounded-full border-2 bg-white px-4 py-2 font-bold whitespace-nowrap";

/**
 * Pills to places on this page.
 */
export function JumpPills({
  label,
  links,
  className,
}: {
  label: string;
  links: readonly { href: string; label: string }[];
  className?: string;
}) {
  return (
    <nav aria-label={label} className={cn("flex flex-wrap gap-3", className)}>
      {links.map((link) => (
        <JumpLink key={link.href} href={link.href} className={chip}>
          {link.label}
        </JumpLink>
      ))}
    </nav>
  );
}
