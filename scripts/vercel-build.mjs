import { execSync } from "node:child_process";

/**
 * The frontend service in vercel.toml is rooted at sites/web, so it runs this
 * from the repo root via `cd ../.. && bun run vercel-build`. The schema is not
 * migrated here: the backend service's build does that (vercel.toml), because
 * goose, which owns the migrations, is part of the Go module.
 */
function run(command) {
  execSync(command, { stdio: "inherit" });
}

// Through turbo so Vercel uses the Remote Cache (TURBO_TOKEN/TURBO_TEAM).
run("bun x turbo run build --filter=@buzz/web");
