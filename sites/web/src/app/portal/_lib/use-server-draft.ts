"use client";

import { useState, type SetStateAction } from "react";

const same = (a: unknown, b: unknown) =>
  JSON.stringify(a) === JSON.stringify(b);

/**
 * Text being edited over a saved value that can change underneath. A refetch
 * never resets what has been typed: a form with no edits takes the new value,
 * and one with edits keeps them and reports `changed`, for a notice.
 *
 * `stored` is a draft as the server would store it, so that a save coming back
 * with a title trimmed is still known, and no other text is taken for it.
 *
 * `latestRevision` names `latest` to the server. `revision` is that of the
 * saved text the draft was edited from, for a save that must not replace
 * another.
 */
export function useServerDraft<D>(
  latest: D,
  hold: boolean,
  stored: (draft: D) => D,
  latestRevision = "",
) {
  const sameSave = (text: D) => same(latest, stored(text));

  const [state, setState] = useState({
    draft: latest,
    // What the draft was last in step with.
    base: latest,
    // The last saved value looked at, so each new one is handled once.
    seen: latest,
    // What was sent since the last save known to have gone through. Any of them
    // may have been saved with its answer lost.
    sent: [] as D[],
    revision: latestRevision,
    changed: false,
  });

  // `hold` is a save or an upload in progress. A value read meanwhile waits for
  // it to settle: it is most likely that save, and if not it is still reported.
  if (!hold && !same(state.seen, latest)) {
    const next = { ...state, seen: latest };
    next.changed = false;
    if (same(state.draft, state.base)) next.draft = next.base = latest;
    else if (sameSave(state.base)) {
      // The save that just went out, with more typed since.
      next.base = latest;
    } else if (sameSave(state.draft)) {
      // A save that went through with its answer lost.
      next.base = state.draft;
    } else if (state.sent.some(sameSave)) {
      // The same, with more typed since.
      next.base = latest;
    } else {
      next.changed = true;
      // Theirs came after anything sent from here.
      next.sent = [];
    }
    if (!next.changed) next.revision = latestRevision;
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
    revision: state.revision,
    /** Call with what is being sent, before the save goes out. */
    markSent: (sent: D) =>
      setState((current) => ({ ...current, sent: [...current.sent, sent] })),
    /** Call with what was sent, before the saved value is read again. */
    markSaved: (sent: D, revision = "") =>
      setState((current) => ({
        ...current,
        base: sent,
        sent: [],
        revision,
        changed: false,
      })),
    load: () =>
      setState({
        draft: latest,
        base: latest,
        seen: latest,
        sent: [],
        revision: latestRevision,
        changed: false,
      }),
  };
}
