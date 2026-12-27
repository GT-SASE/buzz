import { cloneElement, isValidElement, type ReactElement } from "react";

import { Button } from "~/components/ui/button";
import { Label } from "~/components/ui/label";
import { cn } from "~/lib/utils";

/**
 * Officer screens carry a dozen controls per row, so they need a smaller,
 * quieter set than the marketing Button. These wrap the Watermelon primitives
 * so the whole portal inherits their focus and disabled behaviour.
 */
const actionTones = {
  /** The one committing action in a form, or a navigation that matters. */
  primary: "bg-navy text-white hover:bg-navy-deep hover:text-white",
  /** Everything reversible. */
  quiet: "border-navy text-navy hover:bg-dino-pale border-2 bg-white",
  /** Reserved for the confirm step of something destructive. */
  danger:
    "border-destructive text-destructive hover:bg-destructive/10 hover:text-destructive border-2 bg-white",
} as const;

const actionBase = "h-auto min-h-11 px-5 py-2.5 transition duration-200";

export function Action({
  children,
  tone = "quiet",
  type = "button",
  className,
  ...props
}: Omit<React.ComponentProps<typeof Button>, "type" | "variant"> & {
  tone?: keyof typeof actionTones;
  type?: "button" | "submit";
}) {
  return (
    <Button
      {...props}
      type={type}
      variant="ghost"
      className={cn(
        actionBase,
        "disabled:cursor-not-allowed disabled:opacity-45",
        actionTones[tone],
        className,
      )}
    >
      {children}
    </Button>
  );
}

/**
 * A `Button` that, while it cannot act (a request is out, nothing has changed
 * yet), is held with `aria-disabled` instead of `disabled`. A disabled button
 * that has focus drops it to <body> and does not get it back when it is enabled
 * again, so a keyboard or screen-reader member loses their place on every
 * save. Held, it keeps focus and its place in the tab order, a press does
 * nothing (the click is cancelled, so a submit button sends no form and Enter
 * in a field sends none either), and it looks and reads dimmed. Give it the
 * `disabled` condition you would have given a `Button`.
 */
export function SoftButton({
  disabled,
  onClick,
  className,
  ...props
}: React.ComponentProps<typeof Button>) {
  return (
    <Button
      {...props}
      aria-disabled={disabled ? true : undefined}
      onClick={(event) => {
        if (disabled) event.preventDefault();
        else onClick?.(event);
      }}
      className={cn(
        "aria-disabled:pointer-events-none aria-disabled:opacity-50",
        className,
      )}
    />
  );
}

/**
 * Next and Previous: the quiet `Action` look on a `SoftButton`, so the button
 * keeps focus while a page loads and at either end of the list.
 */
export function PageButton({
  className,
  ...props
}: React.ComponentProps<typeof SoftButton>) {
  return (
    <SoftButton
      type="button"
      variant="ghost"
      {...props}
      className={cn(
        actionBase,
        actionTones.quiet,
        "aria-disabled:opacity-45",
        className,
      )}
    />
  );
}

/**
 * A settings form's Save. It is not drawn until there is something to save,
 * and a failed save leaves it there. One that has focus stays drawn, so the
 * member who just pressed it does not lose their place. Its space is kept
 * either way: a press below it takes the focus away, and if the page moved
 * then, the press would land on nothing.
 */
export function SaveButton({
  changed,
  saving,
  disabled,
  children,
}: {
  changed: boolean;
  saving: boolean;
  /** Changed, but not fit to send. */
  disabled?: boolean;
  children: React.ReactNode;
}) {
  return (
    <SoftButton
      type="submit"
      disabled={saving || !changed || disabled}
      className={cn(
        "h-12 w-full sm:w-auto",
        !changed && !saving && "not-focus:invisible",
      )}
    >
      {saving ? "Saving..." : children}
    </SoftButton>
  );
}

/** The placeholder is full-strength muted ink: it is text, so it needs 4.5:1. */
export const inputClass =
  "border-navy-deep text-ink placeholder:text-ink-muted w-full rounded border-2 bg-white px-4 py-2.5 text-base transition";

export function Field({
  label,
  htmlFor,
  hint,
  children,
  className,
}: {
  label: string;
  htmlFor: string;
  hint?: string;
  children: React.ReactNode;
  className?: string;
}) {
  const hintId = hint ? `${htmlFor}-hint` : undefined;

  // Cloned rather than left to the caller: the hint is the only thing that
  // explains what an empty value means, and a describedby you have to remember
  // to pass is one nobody passes.
  const control =
    hintId && isValidElement(children)
      ? cloneElement(
          children as ReactElement<{ "aria-describedby"?: string }>,
          {
            "aria-describedby": hintId,
          },
        )
      : children;

  return (
    <div className={className}>
      <Label htmlFor={htmlFor}>{label}</Label>
      <div className="mt-2">{control}</div>
      {hint && (
        <p id={hintId} className="text-ink-muted text-body-sm mt-1.5">
          {hint}
        </p>
      )}
    </div>
  );
}
