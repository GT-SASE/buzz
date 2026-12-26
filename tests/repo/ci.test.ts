import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "bun:test";

type Step = {
  name?: string;
  if?: string;
  run?: string;
  env?: Record<string, string>;
};
type Job = {
  needs?: string[];
  if?: string;
  "continue-on-error"?: unknown;
  env?: Record<string, string>;
  permissions?: Record<string, string>;
  strategy?: { matrix: Record<string, string[]> };
  steps: Step[];
};

const root = path.resolve(import.meta.dirname, "../..");
const workflow = Bun.YAML.parse(
  readFileSync(path.join(root, ".github/workflows/ci.yml"), "utf8"),
) as {
  permissions: Record<string, string>;
  jobs: Record<string, Job>;
};
const { jobs } = workflow;

describe("the Go tests", () => {
  const go = jobs.go!;
  const slow = go.env!.SLOW_TEST!;

  it("run every test but the slow one, then that one", () => {
    const commands = go.steps
      .filter((step) => step.run?.startsWith("go test"))
      .map((step) => [step.if, step.run]);
    expect(commands).toEqual([
      [undefined, 'go test -race -skip "$SLOW_TEST" ./...'],
      [undefined, 'go test -v -run "$SLOW_TEST" ./internal/imageproc'],
    ]);
  });

  // go test exits 0 when it runs nothing. Were the test moved, renamed or
  // copied, the first step would skip it where the second does not look.
  it("name a slow test that is in the package the second step runs, and only there", () => {
    const name = /^\^(Test\w+)\$$/.exec(slow)?.[1];
    expect(name, `SLOW_TEST is ${slow}`).toBeDefined();
    const backend = path.join(root, "sites/backend");
    // Named folders, not the whole module folder: it holds a node_modules.
    const files = ["*_test.go", "{cmd,db,internal,tests}/**/*_test.go"]
      .flatMap((glob) => [...new Bun.Glob(glob).scanSync(backend)])
      .filter((file) =>
        readFileSync(path.join(backend, file), "utf8").includes(
          `\nfunc ${name}(`,
        ),
      )
      .map((file) => path.dirname(file).replaceAll("\\", "/"));
    expect(files).toEqual(["internal/imageproc"]);
  });
});

describe("the stages", () => {
  // Build after test would make the pipeline as long as both together.
  it("run test and build side by side, each after the checks alone", () => {
    const checks = ["check", "contract", "secret-history"];
    for (const id of ["test", "go", "go-static", "build", "axe-data"]) {
      expect(jobs[id]!.needs, id).toEqual(checks);
    }
  });
});

describe("the CI gate", () => {
  // Branch protection requires ci-ok alone, so a job it does not need could fail
  // and still merge. deploy runs after it.
  it("needs every job before it", () => {
    const before = Object.keys(jobs).filter(
      (id) => id !== "ci-ok" && id !== "deploy",
    );
    expect([...jobs["ci-ok"]!.needs!].sort()).toEqual(before.sort());
    expect(jobs["ci-ok"]!.if).toBe("always()");
    // Nor would a job in a workflow of its own be needed.
    expect(readdirSync(path.join(root, ".github/workflows")).sort()).toEqual([
      "ci.yml",
      "uptime.yml",
    ]);
  });

  it("passes only when every result it needs is success", () => {
    const [step, ...more] = jobs["ci-ok"]!.steps;
    expect(more).toEqual([]);
    expect(step!.if).toBeUndefined();
    expect(step!.env).toEqual({ RESULTS: "${{ toJSON(needs) }}" });
    // Last, so its exit status is the step's.
    expect(step!.run!.trim().split("\n").at(-1)).toBe(
      'jq -e \'all(.[]; .result == "success")\' <<< "$RESULTS" > /dev/null',
    );
  });

  // A job that may fail and still report success would pass the gate.
  it("has no job that continues on error", () => {
    const lenient = Object.entries(jobs)
      .filter(([, job]) => job["continue-on-error"] !== undefined)
      .map(([id]) => id);
    expect(lenient).toEqual([]);
  });

  // A leg no step asks for would only set up, and pass.
  it("has a step for every matrix value", () => {
    const idle = Object.entries(jobs).flatMap(([id, job]) =>
      Object.entries(job.strategy?.matrix ?? {}).flatMap(([key, values]) =>
        values
          .filter(
            (value) =>
              !job.steps.some((step) =>
                step.if?.includes(`matrix.${key} == '${value}'`),
              ),
          )
          .map((value) => `${id}: ${key} ${value}`),
      ),
    );
    expect(idle).toEqual([]);
  });
});

describe("the deploy job", () => {
  const deploy = jobs.deploy!;

  it("runs on pushes to main only, after the gate", () => {
    expect(deploy.needs).toEqual(["ci-ok"]);
    expect(deploy.if).toBe(
      "${{ !cancelled() && github.event_name == 'push' && github.ref == 'refs/heads/main' }}",
    );
  });

  it("is the one job with more than read access to contents", () => {
    expect(workflow.permissions).toEqual({ contents: "read" });
    expect(deploy.permissions).toEqual({ contents: "read", statuses: "read" });
    const others = Object.entries(jobs)
      .filter(([id, job]) => id !== "deploy" && job.permissions)
      .map(([id]) => id);
    expect(others).toEqual([]);
  });
});
