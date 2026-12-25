/**
 * The deploy stage of CI (.github/workflows/ci.yml), on a push to main. Vercel
 * deploys main by its own git integration and reports on the commit's status.
 * This waits for that report on GITHUB_SHA, then runs scripts/smoke.mjs against
 * the live site. It exits 1 when Vercel fails or says nothing in time, or when a
 * live page is down. Once main has moved past the commit it ends with a notice
 * instead of a failure: the newer commit's run checks the site.
 */
const {
  GITHUB_API_URL,
  GITHUB_REPOSITORY,
  GITHUB_SHA,
  GH_TOKEN,
  DEPLOY_TIMEOUT_SECONDS = "1200",
  DEPLOY_POLL_SECONDS = "15",
} = process.env;

async function github(path) {
  const response = await fetch(
    `${GITHUB_API_URL}/repos/${GITHUB_REPOSITORY}/${path}`,
    { headers: { authorization: `Bearer ${GH_TOKEN}` } },
  );
  if (!response.ok) {
    throw new Error(`GitHub answered ${response.status} for ${path}`);
  }
  return response.json();
}

/** The newest status of each Vercel context on the commit. */
async function vercelStatuses() {
  const { statuses } = await github(`commits/${GITHUB_SHA}/status`);
  return statuses.filter(({ context }) => context.startsWith("Vercel"));
}

async function superseded() {
  const { sha } = await github("commits/main");
  return sha !== GITHUB_SHA;
}

/** One line: a workflow command ends at a newline. */
const line = (text) => String(text).replace(/\s+/g, " ");

function fail(message) {
  console.log(`::error title=Production deploy::${line(message)}`);
  process.exit(1);
}

function stopIfSuperseded(isSuperseded) {
  if (!isSuperseded) return;
  console.log(
    `::notice title=Production deploy::main has moved past ${GITHUB_SHA}; the newer commit's run checks the site.`,
  );
  process.exit(0);
}

const deadline = Date.now() + Number(DEPLOY_TIMEOUT_SECONDS) * 1000;
let statuses = [];
for (;;) {
  try {
    statuses = await vercelStatuses();
    if (statuses.length && statuses.every((s) => s.state === "success")) break;
    stopIfSuperseded(await superseded());
  } catch (error) {
    // GitHub's API has its own bad minutes. Ask again until the deadline.
    console.log(line(error));
  }
  const failed = statuses.find(
    (s) => s.state === "failure" || s.state === "error",
  );
  if (failed) {
    fail(
      `Vercel did not deploy ${GITHUB_SHA}: ${failed.description} ${failed.target_url}`,
    );
  }
  if (Date.now() >= deadline) {
    fail(
      statuses.length
        ? `Vercel was still deploying ${GITHUB_SHA} after ${DEPLOY_TIMEOUT_SECONDS} s: ${statuses[0].target_url}`
        : `Vercel reported nothing on ${GITHUB_SHA} in ${DEPLOY_TIMEOUT_SECONDS} s. Check the project's deployments on vercel.com.`,
    );
  }
  await Bun.sleep(Number(DEPLOY_POLL_SECONDS) * 1000);
}

const links = statuses.map((s) => s.target_url).join(" ");
console.log(`Vercel deployed ${GITHUB_SHA}: ${links}`);

const smoke = Bun.spawnSync([process.execPath, "scripts/smoke.mjs"], {
  env: { ...process.env, SMOKE_COMMIT: GITHUB_SHA },
  stdout: "inherit",
  stderr: "inherit",
});
if (smoke.exitCode !== 0) {
  // A newer deploy may have replaced this one under the smoke test.
  stopIfSuperseded(await superseded());
  fail(`The smoke test failed on the deploy of ${GITHUB_SHA}: ${links}`);
}
