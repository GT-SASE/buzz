import { display } from "~/app/portal/_components/styles";
import { Skeleton } from "~/components/ui/skeleton";
import { cn } from "~/lib/utils";

/** A page's figures as one ruled strip: a `<dl>` of `Figure`s. */
export const figureStrip =
  "border-navy-deep border-b-sand grid grid-cols-2 gap-x-6 gap-y-3 border-t-2 border-b py-3.5 lg:flex lg:flex-wrap lg:justify-between";

/** A big number, what it counts, and any notes under them. */
export function Figure({
  label,
  value,
  note,
}: {
  label: string;
  value: string;
  note?: React.ReactNode;
}) {
  return (
    // The number is drawn first and read after its name.
    <div className="flex flex-wrap content-start items-baseline gap-x-2">
      <dt className="text-ink-muted order-2 text-[0.9375rem]">{label}</dt>
      <dd className={cn(display, "order-1 text-[1.625rem] leading-none")}>
        {value}
      </dd>
      {note && (
        <dd className="text-ink-muted order-3 mt-1 basis-full text-[0.8125rem] tabular-nums">
          {note}
        </dd>
      )}
    </div>
  );
}

/** Four placeholder figures, in the strip the real ones fill. */
export function FigureSkeletons() {
  return (
    <div className={figureStrip}>
      {[0, 1, 2, 3].map((figure) => (
        <Skeleton key={figure} className="h-7 w-32 max-w-full" />
      ))}
    </div>
  );
}
