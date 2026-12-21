import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it } from "bun:test";

import { CheckInQr } from "~/app/portal/_components/check-in-qr";
import { checkInQrKey, checkInQrUrl } from "~/app/portal/_lib/check-in-qr";
import { site } from "~/data/site";

const withQueries = (queryClient: QueryClient) =>
  function Wrapper({ children }: { children: React.ReactNode }) {
    return (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    );
  };

const newClient = () =>
  new QueryClient({ defaultOptions: { queries: { retry: false } } });

afterEach(cleanup);

describe("the check-in QR", () => {
  it("shows a placeholder, then the code as an SVG", async () => {
    const { container } = render(<CheckInQr code="ABCD2345EFGH6789" />, {
      wrapper: withQueries(newClient()),
    });
    expect(screen.queryByAltText("Check-in QR code")).toBeNull();
    expect(container.firstElementChild?.getAttribute("data-slot")).toBe(
      "skeleton",
    );

    const image = await screen.findByAltText("Check-in QR code", undefined, {
      timeout: 10_000,
    });
    expect(image.getAttribute("src")).toStartWith("data:image/svg+xml,");
    expect(decodeURIComponent(image.getAttribute("src") ?? "")).toContain(
      "<svg",
    );
  }, 15_000);

  it("paints on the first render from a QR the server already drew, and does not draw it again", async () => {
    const queryClient = newClient();
    const url = checkInQrUrl(site.url, "ABCD2345EFGH6789");
    queryClient.setQueryData(checkInQrKey(url), "<svg>seeded</svg>");

    render(<CheckInQr code="ABCD2345EFGH6789" />, {
      wrapper: withQueries(queryClient),
    });

    // Synchronous: no wait for a query to settle, as in server-rendered HTML.
    const seeded = () =>
      decodeURIComponent(
        screen.getByAltText("Check-in QR code").getAttribute("src") ?? "",
      );
    expect(seeded()).toContain("seeded");

    // Drawing it here would swap in the library's own SVG.
    await new Promise((resolve) => setTimeout(resolve, 100));
    expect(seeded()).toContain("seeded");
  });

  it("draws a different image when the code changes", async () => {
    const view = render(<CheckInQr code="ABCD2345EFGH6789" />, {
      wrapper: withQueries(newClient()),
    });
    const first = (
      await screen.findByAltText("Check-in QR code", undefined, {
        timeout: 10_000,
      })
    ).getAttribute("src");

    view.rerender(<CheckInQr code="WXYZ6789ABCD2345" />);

    await waitFor(
      () => {
        const image = screen.getByAltText("Check-in QR code");
        expect(image.getAttribute("src")).not.toBe(first);
      },
      { timeout: 10_000 },
    );
  }, 15_000);

  it("does not redraw a code it already drew", async () => {
    const queryClient = newClient();
    const wrapper = withQueries(queryClient);
    const first = render(<CheckInQr code="ABCD2345EFGH6789" />, { wrapper });
    const drawn = (
      await screen.findByAltText("Check-in QR code", undefined, {
        timeout: 10_000,
      })
    ).getAttribute("src");
    first.unmount();

    // A second mount under the same client has the image on its first render.
    render(<CheckInQr code="ABCD2345EFGH6789" />, { wrapper });
    expect(screen.getByAltText("Check-in QR code").getAttribute("src")).toBe(
      drawn,
    );
  }, 15_000);
});
