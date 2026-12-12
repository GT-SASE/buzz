import { execSync } from "node:child_process";

/**
 * The frontend service in vercel.toml is rooted at sites/web, so it runs this
 * from the repo root via `cd ../.. && bun run vercel-build`. The schema is not
 * migrated here: the backend service's build does that (vercel.toml), because
 * goose, which owns the migrations, is part of the Go module.
 *
 * It goes through turbo so previews and CI use the Remote Cache
 * (TURBO_TOKEN/TURBO_TEAM). Nothing else does, production above all: `remoteCache.signature`
 * is off, so a cache entry is trusted by its hash alone, and anything that holds
 * the token (same-repo PR CI jobs, preview builds running branch code) could
 * store a `.next` under the hash a production build computes. That hash folds in
 * VERCEL_GIT_COMMIT_SHA, so production only ever hit the remote cache on a
 * redeploy of one commit, and little is lost. `--cache=local:rw` turns off every
 * remote read and write. The check fails closed: a build that is neither a Vercel
 * preview nor CI (an unset VERCEL_ENV included) stays local.
 *
 * @param {Record<string, string | undefined>} env
 */
export function turboBuildCommand(env = process.env) {
  const remote = env.VERCEL_ENV === "preview" || env.GITHUB_ACTIONS === "true";
  const cache = remote ? "" : " --cache=local:rw";
  return `bun x turbo run build --filter=@buzz/web${cache}`;
}

if (import.meta.main) {
  execSync(turboBuildCommand(), { stdio: "inherit" });
}
