import { SaseMark } from "~/components/site/hive";
import { cn } from "~/lib/utils";

/** SASE emblem + chapter name. Nav uses tone="dark", footer tone="light". */
export function Wordmark({ tone }: { tone: "light" | "dark" }) {
  return (
    <span className="flex items-center gap-3">
      <SaseMark tile={tone === "light"} />
      <span className="flex flex-col leading-none">
        <span
          className={cn(
            "font-display text-lg font-bold tracking-tight",
            tone === "dark" ? "text-navy" : "text-white",
          )}
        >
          SASE
        </span>
        <span
          className={cn(
            "mt-1 text-[0.8125rem] font-medium",
            tone === "dark" ? "text-ink-muted" : "text-white/75",
          )}
        >
          Georgia Tech
        </span>
      </span>
    </span>
  );
}

/**
 * Monogram disc. Deliberately avatar-scale rather than a headshot frame — an
 * empty 4:5 box reads as a missing image, a 56px disc reads as a monogram.
 */
export function InitialDisc({
  label,
  photo,
  className,
}: {
  label: string;
  photo?: string;
  className?: string;
}) {
  // Two words give two initials; one word gives its first two letters, so
  // single-word labels never collapse to a lone glyph.
  const words = label.split(/\s+/).filter(Boolean);
  const initials =
    words.length > 1
      ? words
          .slice(0, 2)
          .map((word) => word[0]!.toUpperCase())
          .join("")
      : (words[0] ?? "").slice(0, 2).toUpperCase();

  return (
    <span
      aria-hidden="true"
      className={cn(
        "hex-face ring-gold/30 bg-sand text-navy font-display relative flex size-14 shrink-0 items-center justify-center overflow-hidden rounded-full text-lg font-bold ring-1",
        className,
      )}
    >
      {initials || "GT"}
      {/* A background, not an <img>: one that fails to load draws nothing, so the
          initials show with no broken-image icon and no script. */}
      {photo && (
        <span
          className="absolute inset-0 bg-cover bg-center"
          style={{ backgroundImage: `url(${JSON.stringify(photo)})` }}
        />
      )}
    </span>
  );
}
