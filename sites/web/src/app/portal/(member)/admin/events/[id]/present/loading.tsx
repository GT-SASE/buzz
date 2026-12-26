/** Dark projector shell so the member dashboard never flashes on the wall. */
export default function PresentLoading() {
  return (
    <div
      role="status"
      aria-busy="true"
      aria-live="polite"
      className="bg-navy-deep fixed inset-0 z-50 flex flex-col items-center justify-center overflow-hidden px-8"
    >
      <span className="sr-only">Loading present screen.</span>
      <div
        aria-hidden="true"
        className="h-3 w-32 animate-pulse rounded bg-white/20 motion-reduce:animate-none"
      />
      <div
        aria-hidden="true"
        className="mt-8 h-14 w-full max-w-2xl animate-pulse rounded bg-white/25 motion-reduce:animate-none"
      />
      <p className="mt-10 text-sm text-white/80">Loading present screen</p>
    </div>
  );
}
