import { previousSemester, semester } from "~/lib/terms";

/**
 * A recruiting window. `id` names the semester it recruits for and is chosen
 * when an officer opens it, never recomputed from the clock. It opens when it
 * is created (`createdAt`) and closes at `closesAt`.
 */
type CommitteeCycleWindow = {
  id: string;
  createdAt: Date;
  closesAt: Date;
};

/** A cycle takes applications until its close instant, exclusive. */
function isCommitteeCycleOpen(closesAt: Date, now: Date) {
  return now.getTime() < closesAt.getTime();
}

/**
 * The cycle members apply to at `now`: the newest one open (`createdAt <= now
 * < closesAt`), else the one named for the next semester if it has been opened,
 * else the one named for the current semester (a closed cycle still shows its
 * result), else none. Looking up `semester(now)` alone loses a spring cycle
 * opened in December the moment January starts.
 */
export function currentCommitteeCycle<T extends CommitteeCycleWindow>(
  cycles: readonly T[],
  now: Date,
): T | null {
  const created = cycles.filter(
    (cycle) => cycle.createdAt.getTime() <= now.getTime(),
  );
  const open = created
    .filter((cycle) => isCommitteeCycleOpen(cycle.closesAt, now))
    .reduce<T | null>(
      (newest, cycle) =>
        !newest || cycle.createdAt.getTime() > newest.createdAt.getTime()
          ? cycle
          : newest,
      null,
    );
  const term = semester(now);
  return (
    open ??
    created.find((cycle) => previousSemester(cycle.id) === term) ??
    cycles.find((cycle) => cycle.id === term) ??
    null
  );
}
