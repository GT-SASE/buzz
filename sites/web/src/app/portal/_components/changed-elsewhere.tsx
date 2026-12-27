import { Action } from "~/app/portal/_components/controls";

/** Someone else saved what is being edited here. Saving would replace theirs. */
export function ChangedElsewhere({
  what,
  onLoad,
}: {
  what: string;
  onLoad: () => void;
}) {
  return (
    <div
      role="alert"
      className="border-destructive grid justify-items-start gap-3 rounded border p-4"
    >
      <p className="text-destructive text-body-sm font-semibold">
        Someone else saved {what}. Saving replaces their version.
      </p>
      <Action type="button" onClick={onLoad}>
        Load their version
      </Action>
    </div>
  );
}
