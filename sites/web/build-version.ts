import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import path from "node:path";

type Git = (...args: string[]) => string;

export type Build = { version: string; commit: string };

const dir = import.meta.dirname;

const runGit: Git = (...args) =>
  execFileSync("git", args, { cwd: dir, stdio: ["ignore", "pipe", "pipe"] })
    .toString()
    .trim();

function ownVersion(): string {
  const pkg = JSON.parse(
    readFileSync(path.join(dir, "package.json"), "utf8"),
  ) as { version: string };
  return pkg.version;
}

/**
 * Where a shallow clone is deepened from: the public repository Vercel built
 * from, or this checkout's own `origin` anywhere else.
 */
function deepenFrom(env: Record<string, string | undefined>) {
  const owner = env.VERCEL_GIT_REPO_OWNER;
  const slug = env.VERCEL_GIT_REPO_SLUG;
  return owner && slug ? `https://github.com/${owner}/${slug}.git` : "origin";
}

/**
 * Build version `MAJOR.MINOR.PATCH`: the version in this package's
 * package.json, plus one patch for each merge into main since that line last
 * changed. At 10 the patch rolls into MINOR to stay one digit. Vercel clones with depth 1, which has no history to count,
 * so a shallow clone is deepened from the public repo first.
 */
export function appBuild(
  version: string = ownVersion(),
  git: Git = runGit,
  env: Record<string, string | undefined> = process.env,
): Build {
  const [major, minor, patch] = version.split(".").map(Number);
  let commit = process.env.VERCEL_GIT_COMMIT_SHA?.slice(0, 7) ?? "";
  try {
    commit = git("rev-parse", "--short", "HEAD");
  } catch {
    return { version, commit };
  }
  try {
    if (git("rev-parse", "--is-shallow-repository") === "true") {
      git("fetch", "--quiet", "--unshallow", deepenFrom(env), "HEAD");
    }
    // --first-parent: the base is the merge that brought the change into main,
    // not the side commit, so the release that makes it shows that version.
    const base = git(
      "log",
      "-1",
      "--first-parent",
      "--format=%H",
      "-G^\\s*.version.:",
      "--",
      "package.json",
    );
    const range = base ? ["HEAD", `^${base}`] : ["HEAD"];
    const merges = Number(
      git("rev-list", "--first-parent", "--count", ...range),
    );
    const patches = patch! + merges;
    return {
      version: `${major}.${minor! + Math.floor(patches / 10)}.${patches % 10}`,
      commit,
    };
  } catch (e) {
    const err = e as { stderr?: Buffer; message: string };
    // Loud on purpose: on Vercel's shallow clone a failed deepen lands here,
    // and the build still passes, so the version would freeze unseen.
    const detail = err.stderr?.toString().trim() ?? "";
    console.warn(
      `[version] could not count merges, reporting ${version}: ${detail.length > 0 ? detail : err.message}`,
    );
    return { version, commit };
  }
}
