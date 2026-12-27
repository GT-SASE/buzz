import { cleanup, fireEvent, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, mock, spyOn } from "bun:test";

import { ResumeService } from "../../packages/contract/src/gen/buzz/v1/resume_pb";
import { renderWithRpc } from "../helpers/rpc";

mock.module("sonner", () => ({
  toast: { success: () => undefined, error: () => undefined },
}));

const { ResumeUploadForm } =
  await import("../../sites/web/src/app/portal/(member)/resume/resume-upload-form");

afterEach(cleanup);

describe("the member resume form", () => {
  it("labels the PDF picker and says a file is needed before upload", async () => {
    renderWithRpc(<ResumeUploadForm />, (router) => {
      router.service(ResumeService, { mine: () => ({}) });
    });

    expect(await screen.findByLabelText("PDF")).toBeTruthy();
    // A voice user says the words on the button, so the name holds them.
    expect(
      screen.getByRole("button", { name: /^Choose File/ }).textContent,
    ).toBe("Choose File");
    expect(
      screen
        .getByRole("button", { name: "Upload resume" })
        .getAttribute("aria-disabled"),
    ).toBe("true");
  });

  it("announces a missing file if the form is sent anyway", async () => {
    renderWithRpc(<ResumeUploadForm />, (router) => {
      router.service(ResumeService, { mine: () => ({}) });
    });

    const submit = await screen.findByRole("button", { name: "Upload resume" });
    fireEvent.submit(submit.closest("form")!);
    expect(await screen.findByRole("alert")).toHaveProperty(
      "textContent",
      "Choose a PDF to upload.",
    );
  });

  it("says a dropped upload could not reach the server, not the browser's words", async () => {
    renderWithRpc(<ResumeUploadForm />, (router) => {
      router.service(ResumeService, { mine: () => ({}) });
    });
    await screen.findByLabelText("PDF");
    const input = document.querySelector<HTMLInputElement>("input[type=file]")!;
    // The real input is hidden behind the button.
    await userEvent
      .setup({ pointerEventsCheck: 0 })
      .upload(input, new File(["%PDF-"], "r.pdf", { type: "application/pdf" }));
    expect(await screen.findByText("r.pdf")).toBeTruthy();
    const upload = spyOn(globalThis, "fetch").mockRejectedValue(
      new TypeError("Load failed"),
    );
    try {
      fireEvent.submit(input.closest("form")!);
      expect(await screen.findByRole("alert")).toHaveProperty(
        "textContent",
        "Could not reach the server. Try again.",
      );
    } finally {
      upload.mockRestore();
    }
  });
});
