"use client";

import { ChevronDown } from "lucide-react";
import { useId, useState } from "react";

import { Button } from "~/components/ui/button";
import { cn } from "~/lib/utils";

/**
 * An officer card's one primary action, with the rest behind "More". A
 * disclosure and not a menu: what is inside stays ordinary buttons in the tab
 * order, and their confirm dialogs work as they do anywhere else.
 */
export function MoreActions({
  primary,
  label,
  children,
}: {
  primary: React.ReactNode;
  /** Says which card's "More" this is. Start it with "More". */
  label: string;
  children: React.ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const panelId = useId();

  return (
    <div className="flex flex-wrap gap-2">
      <div className="grid min-w-0 flex-1">{primary}</div>
      <Button
        type="button"
        variant="outline"
        aria-expanded={open}
        aria-controls={panelId}
        aria-label={label}
        onClick={() => setOpen(!open)}
        className="h-11 min-h-11 px-4"
      >
        More
        <ChevronDown
          aria-hidden="true"
          className={cn("size-4", open && "rotate-180")}
        />
      </Button>
      <div id={panelId} hidden={!open} className="grid basis-full gap-2">
        {children}
      </div>
    </div>
  );
}
