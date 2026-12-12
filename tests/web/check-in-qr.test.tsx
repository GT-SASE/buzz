import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it } from "bun:test";

import { CheckInQr } from "~/app/portal/_components/check-in-qr";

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
  it("shows a placeholder, then the code as a PNG", async () => {
    const { container } = render(<CheckInQr code="ABCD2345EFGH6789" />, {
      wrapper: withQueries(newClient()),
    });
    expect(screen.queryByAltText("Check-in QR code")).toBeNull();
    expect(container.firstElementChild?.getAttribute("data-slot")).toBe(
      "skeleton",
    );

    const image = await screen.findByAltText("Check-in QR code");
    expect(image.getAttribute("src")).toStartWith("data:image/png;base64,");
  });

  it("draws a different image when the code changes", async () => {
    const view = render(<CheckInQr code="ABCD2345EFGH6789" />, {
      wrapper: withQueries(newClient()),
    });
    const first = (await screen.findByAltText("Check-in QR code")).getAttribute(
      "src",
    );

    view.rerender(<CheckInQr code="WXYZ6789ABCD2345" />);

    await waitFor(() => {
      const image = screen.getByAltText("Check-in QR code");
      expect(image.getAttribute("src")).not.toBe(first);
    });
  });

  it("does not redraw a code it already drew", async () => {
    const queryClient = newClient();
    const wrapper = withQueries(queryClient);
    const first = render(<CheckInQr code="ABCD2345EFGH6789" />, { wrapper });
    const drawn = (await screen.findByAltText("Check-in QR code")).getAttribute(
      "src",
    );
    first.unmount();

    // A second mount under the same client has the image on its first render.
    render(<CheckInQr code="ABCD2345EFGH6789" />, { wrapper });
    expect(screen.getByAltText("Check-in QR code").getAttribute("src")).toBe(
      drawn,
    );
  });
});
