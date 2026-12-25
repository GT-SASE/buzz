import { ChevronDownIcon } from "lucide-react";

/**
 * A question and its answer as a native <details> row: no client JavaScript.
 * Rows that share a `name` open one at a time, and an open row closes by
 * pressing it again. The summary sits in a heading so the question stays in the
 * document outline.
 */
export function Disclosure({
  id,
  name,
  summary,
  children,
}: {
  id?: string;
  name: string;
  summary: React.ReactNode;
  children: React.ReactNode;
}) {
  return (
    <details
      id={id}
      name={name}
      className="disclosure group border-navy-deep border-t-[3px] wrap-anywhere last-of-type:border-b-[3px]"
    >
      <summary className="active:bg-navy-deep/10 hover:text-navy flex min-h-11 cursor-pointer list-none items-center justify-between gap-5 py-5 text-left [&::-webkit-details-marker]:hidden">
        <h3 className="min-w-0 flex-1 text-[clamp(1.25rem,2.4vw,1.75rem)] leading-tight font-black tracking-tight">
          {summary}
        </h3>
        <ChevronDownIcon
          aria-hidden="true"
          className="pointer-events-none size-6 shrink-0 transition-transform duration-200 group-open:rotate-180 motion-reduce:transition-none"
        />
      </summary>
      <div className="text-body max-w-measure pb-6 leading-relaxed whitespace-pre-line">
        {children}
      </div>
    </details>
  );
}
