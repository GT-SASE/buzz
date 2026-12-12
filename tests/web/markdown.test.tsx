import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "bun:test";

import { Markdown } from "~/components/site/markdown";

describe("Markdown", () => {
  it("renders headings, lists, and tables", () => {
    render(
      <Markdown>{`# Top\n\n- one\n- two\n\n| a | b |\n|---|---|\n| 1 | 2 |`}</Markdown>,
    );
    expect(screen.getByRole("heading", { level: 2, name: "Top" })).toBeTruthy();
    expect(screen.getAllByRole("listitem")).toHaveLength(2);
    expect(screen.getByRole("table")).toBeTruthy();
  });

  it("marks external links noopener and leaves internal ones alone", () => {
    render(<Markdown>{`[out](https://example.com) [in](/join)`}</Markdown>);
    expect(screen.getByRole("link", { name: "out" }).getAttribute("rel")).toBe(
      "noopener noreferrer",
    );
    expect(screen.getByRole("link", { name: "in" }).getAttribute("rel")).toBe(
      null,
    );
  });

  it("loads images lazily and decodes them off the main thread", () => {
    const { container } = render(
      <Markdown>{`![A crowd](https://example.com/crowd.jpg "Title")`}</Markdown>,
    );
    const img = container.querySelector("img")!;
    expect(img.getAttribute("src")).toBe("https://example.com/crowd.jpg");
    expect(img.getAttribute("alt")).toBe("A crowd");
    expect(img.getAttribute("title")).toBe("Title");
    expect(img.getAttribute("loading")).toBe("lazy");
    expect(img.getAttribute("decoding")).toBe("async");
  });

  it("does not render a raw img tag or a javascript: image source", () => {
    const { container } = render(
      <Markdown>{`<img src="https://example.com/raw.jpg" onerror="alert(1)">\n\n![x](javascript:alert(1))`}</Markdown>,
    );
    expect(
      container.querySelector('img[src="https://example.com/raw.jpg"]'),
    ).toBeNull();
    expect(container.querySelector("[onerror]")).toBeNull();
    for (const img of container.querySelectorAll("img")) {
      expect(img.getAttribute("src") ?? "").not.toMatch(/^javascript:/i);
    }
  });

  it("does not render raw HTML or javascript: links", () => {
    const { container } = render(
      <Markdown>{`<script>alert(1)</script><b>raw</b>\n\n[x](javascript:alert(1))`}</Markdown>,
    );
    expect(container.querySelector("script")).toBeNull();
    expect(container.querySelector("b")).toBeNull();
    expect(screen.getByText("x").getAttribute("href") ?? "").not.toMatch(
      /^javascript:/i,
    );
  });
});
