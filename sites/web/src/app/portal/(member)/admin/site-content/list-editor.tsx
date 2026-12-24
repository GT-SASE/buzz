"use client";

import { useRef } from "react";

import { SoftButton } from "~/app/portal/_components/controls";

/** A row of a list a form edits: `key` follows it as it moves. */
export type Keyed<T> = T & { key: string };

let made = 0;
const newKey = () => `row-${made++}`;

export const keyed = <T,>(items: readonly T[]): Keyed<T>[] =>
  items.map((item) => ({ ...item, key: newKey() }));

/** Applies a change to a list, so one made while an upload runs is not lost. */
export type ChangeList<T> = (change: (items: T[]) => T[]) => void;

function moved<T>(items: T[], from: number, to: number) {
  const next = [...items];
  next.splice(to, 0, ...next.splice(from, 1));
  return next;
}

/**
 * The rows of a list with add, remove and move up and down. `children` draws one
 * row's fields. Give `adder` instead of `blank` where a new row starts from
 * something else, such as an upload.
 */
export function ListEditor<T>({
  items,
  setItems,
  noun,
  max,
  blank,
  adder,
  children,
}: {
  items: Keyed<T>[];
  setItems: ChangeList<Keyed<T>>;
  /** "question": names each row and its buttons. */
  noun: string;
  max: number;
  blank?: () => T;
  adder?: (add: (item: T) => void, full: boolean) => React.ReactNode;
  children: (
    item: Keyed<T>,
    update: (change: Partial<T>) => void,
    index: number,
  ) => React.ReactNode;
}) {
  const footer = useRef<HTMLDivElement>(null);
  const full = items.length >= max;
  const add = (item: T) =>
    setItems((current) => [...current, { ...item, key: newKey() }]);
  const heading = noun.charAt(0).toUpperCase() + noun.slice(1);

  return (
    <div className="grid min-w-0 gap-4">
      {items.length === 0 && (
        <p className="text-ink-muted text-body-sm">None yet.</p>
      )}
      <ol className="grid gap-4">
        {items.map((item, i) => (
          <li key={item.key} className="min-w-0">
            <fieldset className="border-navy-deep grid min-w-0 gap-4 rounded-[1.125rem] border-2 p-4">
              <legend className="text-navy-deep px-1 font-bold">
                {heading} {i + 1}
              </legend>
              {children(
                item,
                (change) =>
                  setItems((current) =>
                    current.map((other) =>
                      other.key === item.key ? { ...other, ...change } : other,
                    ),
                  ),
                i,
              )}
              <div className="flex flex-wrap gap-2">
                <SoftButton
                  type="button"
                  variant="outline"
                  className="min-h-11"
                  disabled={i === 0}
                  onClick={() =>
                    setItems((current) => moved(current, i, i - 1))
                  }
                >
                  Move up
                  <span className="sr-only">
                    , {noun} {i + 1}
                  </span>
                </SoftButton>
                <SoftButton
                  type="button"
                  variant="outline"
                  className="min-h-11"
                  disabled={i === items.length - 1}
                  onClick={() =>
                    setItems((current) => moved(current, i, i + 1))
                  }
                >
                  Move down
                  <span className="sr-only">
                    , {noun} {i + 1}
                  </span>
                </SoftButton>
                <SoftButton
                  type="button"
                  variant="outline"
                  className="min-h-11"
                  onClick={() => {
                    setItems((current) =>
                      current.filter((other) => other.key !== item.key),
                    );
                    // The button goes with its row: keep focus in the list.
                    footer.current?.querySelector("button")?.focus();
                  }}
                >
                  Remove
                  <span className="sr-only">
                    {" "}
                    {noun} {i + 1}
                  </span>
                </SoftButton>
              </div>
            </fieldset>
          </li>
        ))}
      </ol>
      <div ref={footer} className="flex flex-wrap items-center gap-3">
        {adder ? (
          adder(add, full)
        ) : (
          <SoftButton
            type="button"
            variant="outline"
            className="min-h-11"
            disabled={full}
            onClick={() => blank && add(blank())}
          >
            Add {noun}
          </SoftButton>
        )}
      </div>
    </div>
  );
}
