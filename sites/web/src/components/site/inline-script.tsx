"use client";

/** React adds a script to the page without running it, so run a copy. */
function runCopy(script: HTMLScriptElement | null) {
  if (!script) return;
  const copy = document.createElement("script");
  copy.text = script.text;
  document.head.append(copy);
  copy.remove();
}

/**
 * A script that runs as the HTML is read, and again when a page change inside
 * the app brings it in. The code must do nothing the second time over the same
 * markup.
 */
export function InlineScript({ code }: { code: string }) {
  return (
    <script
      ref={runCopy}
      suppressHydrationWarning
      dangerouslySetInnerHTML={{ __html: code }}
    />
  );
}
