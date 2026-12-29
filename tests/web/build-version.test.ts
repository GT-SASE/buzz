import { execFileSync } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "bun:test";

import { appBuild } from "../../sites/web/build-version";

function fakeGit(merges: string, shallow = "false") {
  const calls: string[][] = [];
  const git = (...args: string[]) => {
    calls.push(args);
    if (args[0] === "rev-parse" && args[1] === "--short") return "abc1234";
    if (args[0] === "rev-parse") return shallow;
    if (args[0] === "log") return "basesha";
    if (args[0] === "rev-list") return merges;
    return "";
  };
  return { git, calls };
}

afterEach(() => vi.restoreAllMocks());

describe("appBuild", () => {
  it("appends the merge count as the patch", () => {
    expect(appBuild("2.5.0", fakeGit("7").git)).toEqual({
      version: "2.5.7",
      commit: "abc1234",
    });
  });

  it("counts on from the patch in package.json", () => {
    expect(appBuild("2.5.5", fakeGit("0").git).version).toBe("2.5.5");
    expect(appBuild("2.5.5", fakeGit("5").git).version).toBe("2.6.0");
  });

  it("rolls into minor at 10 patches", () => {
    expect(appBuild("2.5.0", fakeGit("9").git).version).toBe("2.5.9");
    expect(appBuild("2.5.0", fakeGit("10").git).version).toBe("2.6.0");
    expect(appBuild("2.5.0", fakeGit("25").git).version).toBe("2.7.5");
  });

  it("shows the new version on the merge that brings a new version into main", () => {
    const dir = mkdtempSync(path.join(tmpdir(), "buzz-version-"));
    const git = (...args: string[]) =>
      execFileSync(
        "git",
        [
          "-c",
          "user.name=test",
          "-c",
          "user.email=test@example.com",
          "-c",
          "commit.gpgsign=false",
          "-c",
          "core.hooksPath=/dev/null",
          ...args,
        ],
        { cwd: dir, stdio: ["ignore", "pipe", "pipe"] },
      )
        .toString()
        .trim();
    const setVersion = (version: string) => {
      writeFileSync(
        path.join(dir, "package.json"),
        `{\n  "version": "${version}"\n}\n`,
      );
      git("add", "package.json");
      git("commit", "--quiet", "-m", version);
    };
    const release = () => {
      git("checkout", "--quiet", "main");
      git("merge", "--quiet", "--no-ff", "-m", "release", "dev");
    };
    try {
      git("init", "--quiet", "--initial-branch=main");
      setVersion("2.4.0");
      git("checkout", "--quiet", "-b", "dev");
      setVersion("2.5.0");
      release();
      expect(appBuild("2.5.0", git).version).toBe("2.5.0");

      git("checkout", "--quiet", "dev");
      git("commit", "--quiet", "--allow-empty", "-m", "more");
      release();
      expect(appBuild("2.5.0", git).version).toBe("2.5.1");
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  it("deepens a shallow clone before counting", () => {
    const { git, calls } = fakeGit("3", "true");
    appBuild("2.5.0", git);
    expect(calls.some((c) => c.includes("--unshallow"))).toBe(true);
  });

  it("deepens from the repository Vercel built, else from origin", () => {
    const fetchedFrom = (env: Record<string, string>) => {
      const { git, calls } = fakeGit("3", "true");
      appBuild("2.5.0", git, env);
      return calls.find((c) => c[0] === "fetch")?.[3];
    };
    expect(
      fetchedFrom({ VERCEL_GIT_REPO_OWNER: "o", VERCEL_GIT_REPO_SLUG: "r" }),
    ).toBe("https://github.com/o/r.git");
    expect(fetchedFrom({})).toBe("origin");
    expect(fetchedFrom({ VERCEL_GIT_REPO_OWNER: "o" })).toBe("origin");
  });

  it("warns and reports the package version when counting fails", () => {
    const warn = vi.spyOn(console, "warn").mockReturnValue();
    const git = (...args: string[]) => {
      if (args[1] === "--short") return "abc1234";
      throw new Error("fetch failed");
    };
    expect(appBuild("2.5.0", git)).toEqual({
      version: "2.5.0",
      commit: "abc1234",
    });
    expect(warn).toHaveBeenCalledOnce();
  });

  it("reports the package version when git is absent", () => {
    const git = () => {
      throw new Error("no git");
    };
    expect(appBuild("2.5.0", git).version).toBe("2.5.0");
  });
});
