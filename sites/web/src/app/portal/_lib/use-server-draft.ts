"use client";

import { useState, type SetStateAction } from "react";

const same = (a: unknown, b: unknown) =>
  JSON.stringify(a) === JSON.stringify(b);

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

  if (!same(state.seen, latest)) {
    const next = { ...state, seen: latest };
    if (same(latest, state.base)) next.changed = false;
    else if (same(state.draft, state.base)) {
      next.draft = next.base = latest;
      next.changed = false;
    }
    // While a save is out, the new value is most likely that save.
    else if (!saving) next.changed = true;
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
