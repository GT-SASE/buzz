"use client";

import { useState, type SetStateAction } from "react";

// Go trims what it saves, so spaces at the ends are not a difference.
const trimmed = (value: unknown) =>
  JSON.stringify(value, (_key, item: unknown) =>
    typeof item === "string" ? item.trim() : item,
  );
const same = (a: unknown, b: unknown) => trimmed(a) === trimmed(b);

/**
 * Text being edited over a saved value that can change underneath. A refetch
 * never resets what has been typed: a form with no edits takes the new value,
 * and one with edits keeps them and reports `changed`, for a notice.
 */
export function useServerDraft<D>(latest: D, saving: boolean) {
  const [state, setState] = useState({
    draft: latest,
    // What the draft was last in step with.
    base: latest,
    // The last saved value looked at, so each new one is handled once.
    seen: latest,
    changed: false,
  });

  // A value read while a save is out waits for the save to settle: it is most
  // likely that save, and if not it still has to be reported.
  if (!saving && !same(state.seen, latest)) {
    const next = { ...state, seen: latest };
    if (same(latest, state.base)) next.changed = false;
    // No edits, or a save that went through with its answer lost.
    else if (same(state.draft, state.base) || same(state.draft, latest)) {
      next.draft = next.base = latest;
      next.changed = false;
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
