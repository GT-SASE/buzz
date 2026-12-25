"use client";

import { createContext, useContext, useRef, useState } from "react";
import { flushSync } from "react-dom";

import { SoftButton } from "~/app/portal/_components/controls";

/**
 * What a form was last filled with. It is a new one after a save or a load,
 * which ends every Undo.
 */
export const FormFilled = createContext<object | null>(null);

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
  const rows = useRef<HTMLOListElement>(null);
  const footer = useRef<HTMLDivElement>(null);
  const filled = useContext(FormFilled);
  const [removed, setRemoved] = useState<
    { item: Keyed<T>; index: number; filled: object | null }[]
  >([]);
  const undoable = removed.filter((gone) => gone.filled === filled);
  const last = undoable.at(-1);
  const focusRow = (row: Element) => {
    const field = row.querySelector("fieldset");
    field?.focus();
    // A tall row can start above the screen or under the sticky header.
    if (field && field.getBoundingClientRect().top < 0) field.scrollIntoView();
  };
  const full = items.length >= max;
  const add = (item: T) =>
    setItems((current) => [...current, { ...item, key: newKey() }]);
  const heading = noun.charAt(0).toUpperCase() + noun.slice(1);
  const undo = () => {
    if (!last) return;
    const at = Math.min(last.index, items.length);
    // Drawn at once, so the row is there to take focus.
    flushSync(() => {
      setRemoved(undoable.slice(0, -1));
      setItems((current) => current.toSpliced(at, 0, last.item));
    });
    const row = rows.current?.children[at];
    if (row) focusRow(row);
  };

  return (
    <div className="grid min-w-0 gap-4">
      {items.length === 0 && (
        <p className="text-ink-muted text-body-sm">None yet.</p>
      )}
      <ol ref={rows} className="grid gap-4">
        {items.map((item, i) => (
          <li key={item.key} className="min-w-0">
            {/* Focusable, so focus can land on a row when another is removed. */}
            <fieldset
              tabIndex={-1}
              className="border-navy-deep grid min-w-0 scroll-mt-20 gap-4 rounded-[1.125rem] border-2 p-4"
            >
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
                    // Drawn at once, so focus moves over the list as it now is.
                    flushSync(() => {
                      setRemoved([...undoable, { item, index: i, filled }]);
                      setItems((current) =>
                        current.filter((other) => other.key !== item.key),
                      );
                    });
                    // The button went with its row. The next row is in its
                    // place; after the last one, the button that adds.
                    const next = rows.current?.children[i];
                    if (next) focusRow(next);
                    else footer.current?.querySelector("button")?.focus();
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
        {last && (
          <SoftButton
            type="button"
            variant="outline"
            className="min-h-11"
            disabled={full}
            onClick={undo}
          >
            Undo remove
            <span className="sr-only">
              , {noun} {last.index + 1}
            </span>
          </SoftButton>
        )}
      </div>
    </div>
  );
}
