"use client";

import { useState, type SetStateAction } from "react";

const same = (a: unknown, b: unknown) =>
  JSON.stringify(a) === JSON.stringify(b);

/** Go trims titles and labels, so a save can come back without its end spaces. */
const trimmed = (value: unknown): unknown =>
  JSON.parse(JSON.stringify(value), (_key, item: unknown) =>
    typeof item === "string" ? item.trim() : item,
  );
const sameSave = (a: unknown, b: unknown) => same(trimmed(a), trimmed(b));

/**
 * Text being edited over a saved value that can change underneath. A refetch
 * never resets what has been typed: a form with no edits takes the new value,
 * and one with edits keeps them and reports `changed`, for a notice.
 */
export function useServerDraft<D>(latest: D, hold: boolean) {
  const [state, setState] = useState({
    draft: latest,
    // What the draft was last in step with.
    base: latest,
    // The last saved value looked at, so each new one is handled once.
    seen: latest,
    changed: false,
  });

  // `hold` is a save or an upload in progress. A value read meanwhile waits for
  // it to settle: it is most likely that save, and if not it is still reported.
  if (!hold && !same(state.seen, latest)) {
    const next = { ...state, seen: latest };
    next.changed = false;
    if (same(state.draft, state.base)) next.draft = next.base = latest;
    else if (sameSave(latest, state.base)) {
      // The save that just went out, with more typed since.
      next.base = latest;
    } else if (sameSave(latest, state.draft)) {
      // A save that went through with its answer lost.
      next.base = state.draft;
    } else next.changed = true;
    setState(next);
  }

  return {
    draft: state.draft,
    setDraft: (value: SetStateAction<D>) =>
      setState((current) => ({
        ...current,
        draft:
          typeof value === "function"
            ? (value as (draft: D) => D)(current.draft)
            : value,
      })),
    dirty: !same(state.draft, state.base),
    changed: state.changed,
    /** Call with what was sent, before the saved value is read again. */
    markSaved: (sent: D) =>
      setState((current) => ({ ...current, base: sent, changed: false })),
    load: () =>
      setState({
        draft: latest,
        base: latest,
        seen: latest,
        changed: false,
      }),
  };
}
