import { readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "bun:test";

type Step = { name?: string; if?: string; run?: string };
type Job = {
  needs?: string[];
  if?: string;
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

describe("the Go test shards", () => {
  const go = jobs.go!;
  const slow = go.env!.SLOW_TEST!;
  const commands = go.steps.flatMap((step) =>
    step.run?.startsWith("go test") ? [[step.if, step.run]] : [],
  );

  // `rest` takes ./... less the slow test and `peak-memory` takes only the slow
  // test, so no package and no test can be left out of both, or run twice.
  it("split the module by one test: every other one, then that one", () => {
    expect(go.strategy!.matrix.shard).toEqual(["rest", "peak-memory"]);
    expect(commands).toEqual([
      ["matrix.shard == 'rest'", 'go test -race -skip "$SLOW_TEST" ./...'],
      [
        "matrix.shard == 'peak-memory'",
        'go test -race -run "$SLOW_TEST" ./internal/imageproc',
      ],
    ]);
  });

  // The slow shard names a package. Were the test moved, renamed or copied,
  // `rest` would skip it where `peak-memory` does not look, or nothing would
  // be slow enough to matter.
  it("name a test that is in the package the slow shard runs, and only there", () => {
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
    for (const id of [
      "test",
      "go",
      "go-static",
      "bot-db",
      "build",
      "axe-data",
      "go-repro",
    ]) {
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
