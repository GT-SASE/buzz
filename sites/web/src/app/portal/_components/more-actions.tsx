"use client";

import { Ellipsis } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";

import { Button } from "~/components/ui/button";
import { cn } from "~/lib/utils";

/**
 * Room for a panel of three (160px) and the phone's tab bar under it (92px, and
 * 34px more over a home indicator).
 */
const ROOM_BELOW = 290;

/**
 * A row's direct button, with the rest behind "...". A disclosure and not a
 * menu: what is inside stays ordinary buttons in the tab order, and their
 * confirm dialogs work as they do anywhere else.
 */
export function MoreActions({
  primary,
  label,
  children,
  className,
}: {
  primary: React.ReactNode;
  /** Says whose "..." this is. Start it with "More". */
  label: string;
  children: React.ReactNode;
  className?: string;
}) {
  const [open, setOpen] = useState(false);
  const [above, setAbove] = useState(false);
  const panelId = useId();
  const root = useRef<HTMLDivElement>(null);

  // A press outside shuts it. It is listened for on the document, as a
  // full-screen layer inside a container-query box covers only that box in
  // older Safari.
  useEffect(() => {
    if (!open) return;
    const press = ({ target }: PointerEvent) => {
      // A dialog over the page owns its presses, those on its backdrop too.
      const dialog = document.querySelector(
        '[role="dialog"], [role="alertdialog"]',
      );
      if (dialog && !dialog.contains(root.current)) return;
      if (!root.current?.contains(target as Node)) setOpen(false);
    };
    document.addEventListener("pointerdown", press);
    return () => document.removeEventListener("pointerdown", press);
  }, [open]);

  return (
    <div
      ref={root}
      className={cn("relative flex gap-2", className)}
      onKeyDown={(event) => {
        // A dialog opened from here is a React child and not a DOM one: its
        // Escape is its own.
        const here = event.currentTarget;
        if (event.key !== "Escape" || !open) return;
        if (!here.contains(event.target as Node)) return;
        setOpen(false);
        here.querySelector<HTMLElement>("[aria-expanded]")?.focus();
      }}
      onBlur={(event) => {
        const next = event.relatedTarget;
        if (!next || event.currentTarget.contains(next)) return;
        if (next.closest('[role="dialog"], [role="alertdialog"]')) return;
        setOpen(false);
      }}
    >
      <div className="grid min-w-0 flex-1">{primary}</div>
      <Button
        type="button"
        variant="outline"
        aria-expanded={open}
        aria-controls={panelId}
        aria-label={label}
        onClick={() => {
          // The panel hangs from this box, which can be taller than the button.
          const bottom = root.current?.getBoundingClientRect().bottom ?? 0;
          setAbove(window.innerHeight - bottom < ROOM_BELOW);
          setOpen(!open);
        }}
        className="text-navy size-11 shrink-0 px-0"
      >
        <Ellipsis aria-hidden="true" className="size-5" />
      </Button>
      <div
        id={panelId}
        hidden={!open}
        className={cn(
          "border-sand absolute right-0 z-20 grid w-max min-w-44 gap-1 rounded border bg-white p-1.5 shadow-lg",
          above ? "bottom-full mb-1" : "top-full mt-1",
        )}
      >
        {children}
      </div>
    </div>
  );
}
