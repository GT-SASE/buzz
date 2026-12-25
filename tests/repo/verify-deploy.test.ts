import { describe, expect, it, setDefaultTimeout } from "bun:test";

const SHA = "a".repeat(40);
const NEWER = "b".repeat(40);
const LINK = "https://vercel.com/team/project/deployment";

// Each case starts two Bun processes, which a busy Windows machine does slowly.
setDefaultTimeout(30_000);

type Scene = {
  /** Vercel's state on the commit at each poll; the last one then stays. */
  vercel: ("pending" | "success" | "failure" | undefined)[];
  /** main's tip. */
  main?: string;
  /** The commit the live backend reports. */
  live?: string;
  timeout?: string;
};

/**
 * Runs scripts/verify-deploy.mjs against one local server that plays both
 * GitHub's API and the live site.
 */
async function verify({ vercel, main = SHA, live = SHA, timeout }: Scene) {
  let polls = 0;
  const server = Bun.serve({
    port: 0,
    fetch(request) {
      const { pathname } = new URL(request.url);
      if (pathname === `/repos/o/r/commits/${SHA}/status`) {
        const state = vercel[Math.min(polls++, vercel.length - 1)];
        return Response.json({
          statuses: state
            ? [
                {
                  context: "Vercel",
                  state,
                  description: "Deployment has failed",
                  target_url: LINK,
                },
              ]
            : [],
        });
      }
      if (pathname === "/repos/o/r/commits/main") {
        return Response.json({ sha: main });
      }
      if (pathname === "/api/backend/version") {
        return Response.json({ version: "1", commit: live.slice(0, 7) });
      }
      // Every page holds what smoke.mjs looks for.
      return new Response(
        'Find your Events SASE Join Contact Continue with Google "icons" <urlset',
      );
    },
  });
  try {
    const url = server.url.origin;
    const run = Bun.spawn([process.execPath, "scripts/verify-deploy.mjs"], {
      env: {
        ...process.env,
        GITHUB_API_URL: url,
        GITHUB_REPOSITORY: "o/r",
        GITHUB_SHA: SHA,
        GH_TOKEN: "token",
        SMOKE_URL: url,
        DEPLOY_POLL_SECONDS: "0",
        DEPLOY_TIMEOUT_SECONDS: timeout ?? "60",
      },
      stdout: "pipe",
      stderr: "pipe",
    });
    const [exitCode, output] = await Promise.all([
      run.exited,
      new Response(run.stdout).text(),
    ]);
    return { exitCode, output, polls };
  } finally {
    await server.stop(true);
  }
}

describe("the deploy check", () => {
  it("waits for Vercel, then smokes the live site for that commit", async () => {
    const run = await verify({ vercel: [undefined, "pending", "success"] });
    expect(run.polls).toBe(3);
    expect(run.output).toContain("All 10 checks passed");
    expect(run.exitCode).toBe(0);
  });

  it("fails with the deployment's link when Vercel fails", async () => {
    const run = await verify({ vercel: ["pending", "failure"] });
    expect(run.output).toContain(
      `::error title=Production deploy::Vercel did not deploy ${SHA}: Deployment has failed ${LINK}`,
    );
    expect(run.output).not.toContain("checks passed");
    expect(run.exitCode).toBe(1);
  });

  it("fails when Vercel never reports", async () => {
    const run = await verify({ vercel: [undefined], timeout: "0" });
    expect(run.output).toContain("Vercel reported nothing");
    expect(run.exitCode).toBe(1);
  });

  it("fails when Vercel is still deploying at the deadline", async () => {
    const run = await verify({ vercel: ["pending"], timeout: "0" });
    expect(run.output).toContain(`still deploying ${SHA} after 0 s: ${LINK}`);
    expect(run.exitCode).toBe(1);
  });

  it("fails when the live backend is another commit's", async () => {
    const run = await verify({ vercel: ["success"], live: NEWER });
    expect(run.output).toContain("The smoke test failed");
    expect(run.exitCode).toBe(1);
  });

  it.each([
    ["before Vercel finishes", { vercel: ["pending" as const] }],
    ["after Vercel failed it", { vercel: ["failure" as const] }],
    ["under the smoke test", { vercel: ["success" as const], live: NEWER }],
  ])("ends cleanly when main moves on %s", async (_, scene) => {
    const run = await verify({ ...scene, main: NEWER });
    expect(run.output).toContain("::notice title=Production deploy::");
    expect(run.output).not.toContain("::error");
    expect(run.exitCode).toBe(0);
  });
});
