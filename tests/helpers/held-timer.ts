/**
 * Holds the timers a component sets for one delay, so a test decides when each
 * fires and what React has rendered by then. A search debounce that fires and
 * a keystroke that lands before React commits the result is a race a real
 * clock can only hit by luck.
 */
export function holdTimers(delay: number) {
  const setReal = window.setTimeout.bind(window);
  const clearReal = window.clearTimeout.bind(window);
  const held = new Map<number, () => void>();
  // Negative, so a held id can never be a real one.
  let nextId = -1;

  window.setTimeout = ((handler: () => void, ms?: number) => {
    if (ms !== delay) return setReal(handler, ms);
    const id = nextId--;
    held.set(id, handler);
    return id;
  }) as typeof window.setTimeout;
  window.clearTimeout = ((id?: number) => {
    if (id !== undefined && held.delete(id)) return;
    clearReal(id);
  }) as typeof window.clearTimeout;

  return {
    /** How many are waiting. */
    get size() {
      return held.size;
    },
    /**
     * Runs the oldest held timer the way the browser does: outside act, so a
     * state it sets waits for React's scheduler instead of committing at once.
     */
    fire() {
      const [first] = held;
      if (!first) throw new Error(`no timer held for ${delay} ms`);
      held.delete(first[0]);
      const env = globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean };
      const was = env.IS_REACT_ACT_ENVIRONMENT;
      env.IS_REACT_ACT_ENVIRONMENT = false;
      try {
        first[1]();
      } finally {
        env.IS_REACT_ACT_ENVIRONMENT = was;
      }
    },
    release() {
      window.setTimeout = setReal;
      window.clearTimeout = clearReal;
      held.clear();
    },
  };
}
