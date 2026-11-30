import { execFile } from "node:child_process";
import { pathToFileURL } from "node:url";
import { promisify } from "node:util";

import { readdirSync } from "node:fs";

import { readRepoFile, repoPath } from "./repo";

const run = promisify(execFile);

/** Root plus each directory matched by the root workspaces globs ("" is the root). */
function workspaceDirs(): string[] {
  const globs =
    (JSON.parse(readRepoFile("package.json")) as { workspaces?: string[] })
      .workspaces ?? [];
  const dirs = [""];
  for (const glob of globs) {
    const base = glob.replace(/\/\*$/, "");
    for (const e of readdirSync(repoPath(base), { withFileTypes: true })) {
      if (e.isDirectory()) dirs.push(`${base}/${e.name}`);
    }
  }
  return dirs;
}

async function isShallow(): Promise<boolean> {
  return (
    (
      await run("git", ["rev-parse", "--is-shallow-repository"], {
        cwd: repoPath("sites/web"),
        timeout: 5_000,
      })
    ).stdout.trim() === "true"
  );
}

/** The workspaces whose package.json version differs from the site's. */
export function versionMismatches(): string[] {
  const site = (
    JSON.parse(readRepoFile("sites/web/package.json")) as { version: string }
  ).version;
  return workspaceDirs().flatMap((dir) => {
    const w = JSON.parse(readRepoFile(dir, "package.json")) as {
      name: string;
      version: string;
    };
    return w.version === site ? [] : [`${w.name} ${w.version}`];
  });
}

async function gh(...args: string[]): Promise<string> {
  const { stdout } = await run("gh", args, { timeout: 30_000 });
  return stdout.trim();
}

const REPO = "GT-SASE/buzz";

export type CommitStatus = {
  context: string;
  state: string;
  /** GitHub sends null for a status with no description. */
  description: string | null;
};

/** GitHub lists statuses newest first and keeps history: keep one per context. */
export function latestVercelStatuses(statuses: CommitStatus[]): CommitStatus[] {
  const seen = new Set<string>();
  return statuses.filter((s) => {
    if (!/vercel/i.test(s.context) || seen.has(s.context)) return false;
    seen.add(s.context);
    return true;
  });
}

export type CiRun = {
  conclusion: string | null;
  status: string;
  headSha: string;
  url: string;
  displayTitle?: string;
};

/** The newest CI run on main; `mainSha` flags a run for an older commit. */
export function formatCiRun(runs: CiRun[], mainSha?: string): string {
  const r = runs[0];
  if (!r) return "CI: no runs found";
  const state = r.conclusion ?? r.status;
  const stale =
    mainSha && r.headSha !== mainSha
      ? ` (run is for ${r.headSha.slice(0, 7)}, not main's ${mainSha.slice(0, 7)})`
      : "";
  return `CI: ${state}${stale}${state === "success" ? "" : ` NOT GREEN ${r.url}`}`;
}

/** Latest CI conclusion for main. Degrades to a message when gh is missing or fails. */
export async function ciStatus(
  runGh: (...args: string[]) => Promise<string> = gh,
  mainSha?: string,
): Promise<string> {
  try {
    const out = await runGh(
      "run",
      "list",
      "--repo",
      REPO,
      "--workflow",
      "CI",
      "--branch",
      "main",
      "--limit",
      "1",
      "--json",
      "conclusion,status,headSha,url,displayTitle",
    );
    return formatCiRun(JSON.parse(out) as CiRun[], mainSha);
  } catch (e) {
    return `CI: unavailable (${(e as Error).message.split("\n")[0]})`;
  }
}

/** The main-commit line: sha, subject, Vercel state per context, then CI. */
export function formatMain(
  sha: string,
  subject: string,
  statuses: CommitStatus[],
  ci: string,
): string {
  const vercel = latestVercelStatuses(statuses)
    .map((s) => {
      if (s.state === "success") return "ok";
      const why = s.description?.slice(0, 80);
      return why ? `${s.state} (${why})` : s.state;
    })
    .join(", ");
  return `main ${sha.slice(0, 7)} ${subject}; vercel ${vercel || "none"}; ${ci}`;
}

/** Never touches /api/health or any route that reads the database. */
export async function status(): Promise<string> {
  const lines = [`version ${await serverVersion()}`];
  const mismatched = versionMismatches();
  if (mismatched.length > 0) lines.push(`MISMATCH ${mismatched.join(", ")}`);
  try {
    const sha = await gh("api", `repos/${REPO}/commits/main`, "--jq", ".sha");
    const subject = await gh(
      "api",
      `repos/${REPO}/commits/${sha}`,
      "--jq",
      '.commit.message | split("\\n")[0]',
    );
    const statuses = JSON.parse(
      await gh("api", `repos/${REPO}/commits/${sha}/statuses`),
    ) as CommitStatus[];
    lines.push(formatMain(sha, subject, statuses, await ciStatus(gh, sha)));
  } catch (e) {
    lines.push(`github unavailable (${(e as Error).message.split("\n")[0]})`);
  }
  try {
    const res = await fetch("https://buzzsase.vercel.app/", {
      signal: AbortSignal.timeout(15_000),
    });
    const m = /v(?:<!-- -->)?(\d+\.\d+\.\d+)/.exec(await res.text());
    lines.push(`live ${m ? `v${m[1]}` : "no version"} (HTTP ${res.status})`);
  } catch (e) {
    lines.push(`live unreachable: ${(e as Error).message}`);
  }
  return lines.join("\n");
}

/**
 * The site's version (footer vX.Y.Z), computed once at startup. A shallow clone
 * would make appBuild fetch over the network, so it gets MAJOR.MINOR.0 from
 * package.json instead.
 */
export async function serverVersion(): Promise<string> {
  const pkg = JSON.parse(readRepoFile("sites/web/package.json")) as {
    version: string;
  };
  const [major, minor] = pkg.version.split(".");
  const fallback = `${major}.${minor}.0`;
  try {
    if (await isShallow()) return fallback;
    const { appBuild } = (await import(
      pathToFileURL(repoPath("sites/web/build-version.ts")).href
    )) as { appBuild: () => { version: string } };
    return appBuild().version;
  } catch {
    return fallback;
  }
}
