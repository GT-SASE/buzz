"use client";

import { useRef, useState } from "react";
import { toast } from "sonner";

import { SoftButton } from "~/app/portal/_components/controls";
import { PAGE_IMAGE_TYPES, uploadPageImage } from "../pages/upload-page-image";

/** A button that uploads one picture through the page builder's route. */
export function ImagePicker({
  label,
  disabled = false,
  onUploaded,
}: {
  label: string;
  disabled?: boolean;
  onUploaded: (url: string) => void;
}) {
  const input = useRef<HTMLInputElement>(null);
  const [uploading, setUploading] = useState(false);

  const upload = async (file: File) => {
    setUploading(true);
    const result = await uploadPageImage(file);
    setUploading(false);
    if (input.current) input.current.value = "";
    if ("error" in result) toast.error(result.error);
    else onUploaded(result.url);
  };

  return (
    <>
      {/* The button opens the picker, so the input stays out of the tab order. */}
      <input
        ref={input}
        type="file"
        accept={PAGE_IMAGE_TYPES}
        aria-label={`${label} file`}
        tabIndex={-1}
        className="sr-only"
        onChange={(event) => {
          const file = event.target.files?.[0];
          if (file) void upload(file);
        }}
      />
      <SoftButton
        type="button"
        variant="outline"
        className="min-h-11"
        disabled={disabled || uploading}
        onClick={() => input.current?.click()}
      >
        {uploading ? "Uploading..." : label}
      </SoftButton>
    </>
  );
}
