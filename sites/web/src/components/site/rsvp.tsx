"use client";

import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useReducer,
  useRef,
  useSyncExternalStore,
} from "react";

import {
  fetchRsvpState,
  fetchSignedIn,
  RsvpRequestError,
  sendCancel,
  sendRsvp,
  type RsvpState,
} from "~/lib/rsvp-client";

/**
 * RSVP on the public event pages, which are prerendered and so cannot know who
 * is looking. The server renders the signed-out answer, a "Sign in to RSVP"
 * link, and passes it in as `children`. After the page paints, `RsvpProvider`
 * asks whether there is a session and which events it has RSVPed to, once for
 * the whole page, and `RsvpControl` swaps the link for the member's own state.
 * A signed-out visitor never sees anything change.
 *
 * Plain markup and plain `fetch`, no `cn`, ui kit, icon library or tRPC client:
 * this file is client JS on every /events page. tests/web/public-bundle.test.ts
 * keeps those imports out.
 */

type Session = "checking" | "signed-out" | "signed-in";

type Entry = {
  going: boolean;
  /** Place in the line for a seat (1 is next), or 0 when not waiting. */
  waitlist: number;
  /** No seat left, so the button joins the waitlist instead. */
  full: boolean;
  busy: boolean;
  /** The visitor did something, so the result is announced. Loading is not. */
  acted: boolean;
  /** What happened beyond "going": a calendar invite, a cancellation. */
  detail: string;
  error: string;
};

const idle: Entry = {
  going: false,
  waitlist: 0,
  full: false,
  busy: false,
  acted: false,
  detail: "",
  error: "",
};

type State = { session: Session; entries: Record<string, Entry> };

type Action =
  | { type: "signed-out" }
  | { type: "signed-in"; state: RsvpState }
  | { type: "busy"; id: string }
  | {
      type: "done";
      id: string;
      going: boolean;
      waitlist: number;
      detail: string;
    }
  | { type: "failed"; id: string; error: string };

function reduce(state: State, action: Action): State {
  const at = (id: string) => state.entries[id] ?? idle;
  const put = (id: string, entry: Entry): State => ({
    ...state,
    entries: { ...state.entries, [id]: entry },
  });
  switch (action.type) {
    case "signed-out":
      return { ...state, session: "signed-out" };
    case "signed-in":
      return {
        session: "signed-in",
        entries: {
          ...Object.fromEntries(
            action.state.full.map((id) => [id, { ...idle, full: true }]),
          ),
          ...Object.fromEntries(
            action.state.waitlisted.map(({ eventId, position }) => [
              eventId,
              { ...idle, full: true, waitlist: position },
            ]),
          ),
          ...Object.fromEntries(
            action.state.going.map((id) => [id, { ...idle, going: true }]),
          ),
        },
      };
    case "busy":
      return put(action.id, { ...at(action.id), busy: true, error: "" });
    case "done":
      return put(action.id, {
        going: action.going,
        waitlist: action.waitlist,
        // Leaving the waitlist or an RSVP may leave the event full or not;
        // the next load says. Until then a leaver is offered a plain RSVP.
        full: action.waitlist > 0 || at(action.id).full,
        busy: false,
        acted: true,
        detail: action.detail,
        error: "",
      });
    case "failed":
      return put(action.id, {
        ...at(action.id),
        busy: false,
        error: action.error,
      });
  }
}

type Rsvp = {
  session: Session;
  entries: Record<string, Entry>;
  /** `pressed` is the button that asked: focus on it follows the control that replaces it. */
  act: (
    eventId: string,
    going: boolean,
    pressed?: HTMLElement,
  ) => Promise<void>;
  /** True once for an event whose pressed button still had focus when it was replaced. */
  claimFocus: (eventId: string) => boolean;
};

const RsvpContext = createContext<Rsvp | null>(null);

/** `?rsvp=1`: the sign-in round trip says "RSVP when I get back". */
function returnedToRsvp() {
  return new URLSearchParams(window.location.search).get("rsvp") === "1";
}

/** So a refresh does not ask again. */
function forgetReturnedToRsvp() {
  const url = new URL(window.location.href);
  url.searchParams.delete("rsvp");
  window.history.replaceState(
    null,
    "",
    `${url.pathname}${url.search}${url.hash}`,
  );
}

/**
 * The visitor's own click on "Sign in to RSVP", remembered for this tab. The
 * URL alone cannot be trusted to mean "RSVP me": anyone can send a signed-in
 * member a link ending in `?rsvp=1`, and a state change that a link can cause
 * is the one thing a cross-site page must not be able to do. A tab's
 * `sessionStorage` survives the trip to Google and back and is not something
 * another site can write. Storage that is blocked just means nothing is
 * remembered: the visitor comes back to an RSVP button instead.
 */
const INTENT_KEY = "buzz:rsvp-intent";
const INTENT_TTL_MS = 15 * 60 * 1000;

function rememberIntent(eventId: string) {
  try {
    window.sessionStorage.setItem(
      INTENT_KEY,
      JSON.stringify({ id: eventId, at: Date.now() }),
    );
  } catch {
    // Blocked storage: the RSVP button is the fallback.
  }
}

/** True once, and only for the event the visitor asked about a moment ago. */
function takeIntent(eventId: string) {
  try {
    const stored = window.sessionStorage.getItem(INTENT_KEY);
    window.sessionStorage.removeItem(INTENT_KEY);
    if (!stored) return false;
    const intent = JSON.parse(stored) as { id?: unknown; at?: unknown };
    return (
      intent.id === eventId &&
      typeof intent.at === "number" &&
      Date.now() - intent.at < INTENT_TTL_MS
    );
  } catch {
    return false;
  }
}

/**
 * One session check and one RSVP lookup for every control inside it.
 * `eventIds` are the events a control may appear for. `returnTo` is the one
 * event whose page is the landing spot after sign-in. Arriving there with
 * `?rsvp=1` drops the flag, and if the visitor asked to RSVP on this tab (see
 * `rememberIntent`) and has a session, RSVPs once and shows the confirmed state.
 */
export function RsvpProvider({
  eventIds,
  returnTo,
  children,
}: {
  eventIds: string[];
  returnTo?: string;
  children: React.ReactNode;
}) {
  const [state, dispatch] = useReducer(reduce, {
    session: "checking",
    entries: {},
  });
  const ids = eventIds.join(",");
  // The event whose control should take focus when it next renders a button.
  const refocus = useRef<string | null>(null);

  const act = useCallback(
    async (eventId: string, going: boolean, pressed?: HTMLElement) => {
      refocus.current = null;
      dispatch({ type: "busy", id: eventId });
      // The pressed button is replaced when the answer arrives (RSVP gives way
      // to Cancel), and a removed element hands focus to <body>. A button that
      // is only held, not disabled, still has focus now; one the visitor tabbed
      // away from does not, and is left alone.
      const keepFocus = () => {
        if (pressed && document.activeElement === pressed) {
          refocus.current = eventId;
        }
      };
      try {
        if (going) {
          const result = await sendRsvp(eventId);
          keepFocus();
          dispatch({
            type: "done",
            id: eventId,
            going: !result.waitlisted,
            waitlist: result.waitlistPosition ?? 0,
            detail: result.waitlisted
              ? "Open seats go to the waitlist in order."
              : result.invited
                ? "Calendar invite sent."
                : "",
          });
        } else {
          const { uninvited } = await sendCancel(eventId);
          keepFocus();
          dispatch({
            type: "done",
            id: eventId,
            going: false,
            waitlist: 0,
            detail: uninvited
              ? "RSVP cancelled and taken off your calendar."
              : "RSVP cancelled.",
          });
        }
      } catch (error) {
        dispatch({
          type: "failed",
          id: eventId,
          error:
            error instanceof RsvpRequestError
              ? error.message
              : "Could not save that. Try again.",
        });
      }
    },
    [],
  );

  const claimFocus = useCallback((eventId: string) => {
    if (refocus.current !== eventId) return false;
    refocus.current = null;
    return true;
  }, []);

  useEffect(() => {
    if (!ids) return;
    let cancelled = false;
    void (async () => {
      if (!(await fetchSignedIn())) {
        if (!cancelled) dispatch({ type: "signed-out" });
        return;
      }
      let state: RsvpState = { going: [], waitlisted: [], full: [] };
      try {
        state = await fetchRsvpState(ids.split(","));
      } catch {
        // Unknown counts as not going: the button is still right, and an RSVP
        // that already exists is a no-op on the server.
      }
      if (cancelled) return;
      dispatch({ type: "signed-in", state });
      if (returnTo && returnedToRsvp()) {
        forgetReturnedToRsvp();
        const asked = takeIntent(returnTo);
        const already =
          state.going.includes(returnTo) ||
          state.waitlisted.some((row) => row.eventId === returnTo);
        if (asked && !already) await act(returnTo, true);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [ids, returnTo, act]);

  const value = useMemo(
    () => ({
      session: state.session,
      entries: state.entries,
      act,
      claimFocus,
    }),
    [state, act, claimFocus],
  );
  return <RsvpContext value={value}>{children}</RsvpContext>;
}

const noSubscription = () => () => undefined;

/*
 * While a request is out the button says so and stays in the tab order, held
 * with `aria-disabled` instead of `disabled`: a disabled button that has focus
 * drops it to <body> and does not get it back, so a keyboard or screen-reader
 * visitor would lose their place on every RSVP. The handlers ignore a press
 * while `busy`.
 */

const primary =
  "bg-navy hover:bg-navy-deep active:bg-navy-deep text-body-sm inline-flex min-h-11 cursor-pointer items-center justify-center rounded-full px-6 py-3 font-bold text-white transition aria-disabled:cursor-wait aria-disabled:opacity-70 motion-safe:active:scale-[0.98]";
/** The site's primary `Button`, resolved, for the one RSVP that leads a page. */
const primaryLarge =
  "group bg-navy hover:bg-navy-deep active:bg-navy-deep text-body inline-flex cursor-pointer items-center justify-center gap-3 rounded-full px-7 py-4 font-bold [font-stretch:112%] text-white transition duration-200 aria-disabled:cursor-wait aria-disabled:opacity-70 motion-safe:active:scale-[0.98] max-sm:w-full max-sm:min-w-0 max-sm:whitespace-normal";
const quiet =
  "text-navy-deep decoration-gold-bright hover:decoration-navy-deep active:text-navy text-body-sm inline-flex min-h-11 cursor-pointer items-center py-3 font-bold underline decoration-[3px] underline-offset-4 transition aria-disabled:cursor-wait aria-disabled:opacity-60";
/** Going, at the pill's size, in the gold of the portal's "Going" badge. */
const goingLarge =
  "bg-gold-bright text-navy-deep text-body inline-flex items-center justify-center rounded-full px-7 py-4 font-bold [font-stretch:112%] shadow-[inset_0_0_0_2px_var(--navy-deep)]";
const quietLarge = quiet.replace("text-body-sm", "text-body");

function Check() {
  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={2.5}
      strokeLinecap="round"
      strokeLinejoin="round"
      className="size-4 shrink-0"
    >
      <path d="M20 6 9 17l-5-5" />
    </svg>
  );
}

/**
 * The RSVP slot for one event: its own row, at least a button tall, so
 * swapping the sign-in link for the member's state moves nothing.
 * `children` is the signed-out link the server rendered.
 */
export function RsvpControl({
  eventId,
  title,
  startsAt,
  prominent = false,
  children,
}: {
  eventId: string;
  title: string;
  /** ISO time. RSVPs close at the start, as the server enforces. */
  startsAt: string;
  /** The page's lead action: the large pill, with the slot sized to it. */
  prominent?: boolean;
  children: React.ReactNode;
}) {
  const rsvp = useContext(RsvpContext);
  // False while hydrating, so the first client render matches the server's.
  const closed = useSyncExternalStore(
    noSubscription,
    () => Date.now() >= Date.parse(startsAt),
    () => false,
  );
  if (!rsvp) return <div className="w-full">{children}</div>;

  const entry = rsvp.entries[eventId] ?? idle;
  const signedIn = rsvp.session === "signed-in";
  const going = signedIn && entry.going;
  const waiting = signedIn && entry.waitlist > 0;
  const forTitle = <span className="sr-only"> for {title}</span>;
  const press = (going: boolean) => (event: React.MouseEvent<HTMLElement>) => {
    if (!entry.busy) void rsvp.act(eventId, going, event.currentTarget);
  };
  // The button that replaced the pressed one takes its focus.
  const focusClaimed = (button: HTMLButtonElement | null) => {
    if (button && rsvp.claimFocus(eventId)) button.focus();
  };

  let body: React.ReactNode;
  if (closed && !going && !waiting) {
    body = (
      <span className="text-ink-muted text-body-sm py-3">
        RSVPs are closed.
      </span>
    );
  } else if (!signedIn) {
    // `contents` keeps the wrapper out of the layout; the click still passes through it.
    body = (
      <div className="contents" onClickCapture={() => rememberIntent(eventId)}>
        {children}
      </div>
    );
  } else if (waiting) {
    body = (
      <>
        {prominent ? (
          <span className={goingLarge}>Waitlist, number {entry.waitlist}</span>
        ) : (
          <span className="text-navy text-body-sm inline-flex items-center gap-2 py-3 font-semibold">
            Waitlist, number {entry.waitlist}
          </span>
        )}
        {!closed && (
          <button
            type="button"
            className={prominent ? quietLarge : quiet}
            ref={focusClaimed}
            aria-disabled={entry.busy}
            onClick={press(false)}
          >
            {entry.busy ? "Leaving…" : "Leave waitlist"}
            {forTitle}
          </button>
        )}
      </>
    );
  } else if (going) {
    body = (
      <>
        {prominent ? (
          <span className={goingLarge}>You&rsquo;re going</span>
        ) : (
          <span className="text-navy text-body-sm inline-flex items-center gap-2 py-3 font-semibold">
            <Check />
            You&rsquo;re going
          </span>
        )}
        {!closed && (
          <button
            type="button"
            className={prominent ? quietLarge : quiet}
            ref={focusClaimed}
            aria-disabled={entry.busy}
            onClick={press(false)}
          >
            {entry.busy ? "Cancelling…" : "Cancel RSVP"}
            {forTitle}
          </button>
        )}
      </>
    );
  } else {
    body = (
      <button
        type="button"
        className={prominent ? primaryLarge : primary}
        ref={focusClaimed}
        aria-disabled={entry.busy}
        onClick={press(true)}
      >
        {entry.busy ? "Saving…" : entry.full ? "Join waitlist" : "RSVP"}
        {forTitle}
      </button>
    );
  }

  const announcement = !entry.acted
    ? ""
    : waiting
      ? `You're on the waitlist, number ${entry.waitlist}.${entry.detail ? ` ${entry.detail}` : ""}`
      : going
        ? `You're going.${entry.detail ? ` ${entry.detail}` : ""}`
        : entry.detail;

  return (
    <div className="w-full">
      <div
        className={`flex flex-wrap items-center gap-x-5 gap-y-1 ${prominent ? "min-h-[3.6rem]" : "min-h-11"}`}
      >
        {body}
        {entry.detail && (
          <span aria-hidden="true" className="text-ink-muted text-body-sm">
            {entry.detail}
          </span>
        )}
      </div>
      {entry.error && (
        <p
          role="alert"
          className="border-destructive bg-destructive/5 text-destructive text-body-sm mt-2 rounded-lg border-2 px-3 py-2 font-semibold"
        >
          {entry.error}
        </p>
      )}
      {/* Always present, so a screen reader is already listening when it fills. */}
      <span role="status" className="sr-only">
        {announcement}
      </span>
    </div>
  );
}
