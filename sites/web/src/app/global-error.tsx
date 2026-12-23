"use client";

import { useEffect } from "react";

/**
 * Root error boundary. Replaces the entire document shell, so html/body must
 * be rendered here — the root layout is not available when this mounts.
 */
export default function GlobalError({
  error,
  reset,
}: {
  error: Error & { digest?: string };
  reset: () => void;
}) {
  useEffect(() => {
    console.error("Root render failed:", error);
  }, [error]);

  return (
    <html lang="en">
      <head>
        <title>Something went wrong · GT SASE</title>
        <style>{`
          :root { color-scheme: light; }
          * { box-sizing: border-box; }
          body {
            margin: 0;
            min-height: 100vh;
            display: flex;
            align-items: center;
            justify-content: center;
            background: #eef1f4;
            color: #0f1f30;
            font-family: ui-sans-serif, system-ui, -apple-system, "Segoe UI", sans-serif;
            padding: 1.5rem;
          }
          .ge-card {
            max-width: 30rem;
            width: 100%;
            background: #ffffff;
            border: 1px solid rgb(15 31 48 / 0.13);
            border-top: 3px solid #eaaa00;
            border-radius: 0.75rem;
            padding: 2rem;
          }
          .ge-actions {
            display: flex;
            flex-wrap: wrap;
            gap: 0.75rem;
            margin-top: 1.5rem;
          }
          .ge-btn {
            display: inline-flex;
            align-items: center;
            justify-content: center;
            min-height: 2.75rem;
            padding: 0.625rem 1.25rem;
            border-radius: 0.5rem;
            font-size: 0.875rem;
            font-weight: 600;
            text-decoration: none;
            cursor: pointer;
            transition: background-color 150ms ease;
          }
          .ge-btn-primary {
            background: #eaaa00;
            color: #003057;
            border: 1px solid transparent;
          }
          .ge-btn-primary:hover { background: #b3a369; }
          .ge-btn-secondary {
            background: #ffffff;
            color: #003057;
            border: 1px solid rgb(15 31 48 / 0.13);
          }
          .ge-btn-secondary:hover { background: #eef1f4; }
          .ge-btn:focus-visible {
            outline: 2px solid #003057;
            outline-offset: 2px;
            box-shadow: 0 0 0 4px #eaaa00;
          }
          @media (prefers-reduced-motion: reduce) {
            .ge-btn { transition: none; }
          }
        `}</style>
      </head>
      <body>
        <main className="ge-card" role="alert">
          <h1
            style={{
              fontSize: "1.625rem",
              fontWeight: 800,
              color: "#003057",
              margin: "0 0 0.75rem",
              letterSpacing: "-0.02em",
            }}
          >
            Something went wrong.
          </h1>
          <p
            style={{
              margin: 0,
              color: "#4a5866",
              lineHeight: 1.6,
              fontSize: "0.9375rem",
            }}
          >
            The site could not load. This is usually temporary. Try again, or go
            back to the homepage.
          </p>
          <div className="ge-actions">
            <button
              type="button"
              onClick={reset}
              className="ge-btn ge-btn-primary"
            >
              Try again
            </button>
            {/* react-doctor-disable-next-line react-doctor/nextjs-no-a-element -- root error boundary has no router; full reload discards the broken document */}
            <a href="/" className="ge-btn ge-btn-secondary">
              Back to home
            </a>
          </div>
          {error.digest && (
            <p
              style={{
                marginTop: "1.5rem",
                marginBottom: 0,
                fontFamily: "ui-monospace, monospace",
                fontSize: "0.75rem",
                color: "#4a5866",
              }}
            >
              Reference {error.digest}
            </p>
          )}
        </main>
      </body>
    </html>
  );
}
