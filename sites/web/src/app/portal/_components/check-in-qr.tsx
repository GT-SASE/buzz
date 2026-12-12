"use client";

import { useQuery } from "@tanstack/react-query";

import { Skeleton } from "~/components/ui/skeleton";
import { site } from "~/data/site";
import { cn } from "~/lib/utils";

/** Fragment, not query: the bearer must not land in server logs or Referer. */
export function checkInQrUrl(origin: string, code: string) {
  return `${origin}/portal/check-in#code=${code}`;
}

/**
 * True black on white, with a wide quiet zone. Navy-on-cream on a projector
 * washes out under room lights and phones refuse the code until the lights
 * go off.
 */
export const CHECK_IN_QR_RENDER = {
  errorCorrectionLevel: "M" as const,
  margin: 4,
  width: 1024,
  color: { dark: "#000000ff", light: "#ffffffff" },
};

export function CheckInQr({
  code,
  className,
}: {
  code: string;
  className?: string;
}) {
  const url = checkInQrUrl(site.url, code);
  // The qrcode library loads only when a QR is shown. The data URL is a pure
  // function of `url`, so it is never stale and never refetched.
  const { data: qr } = useQuery({
    queryKey: ["check-in-qr", url],
    queryFn: async () => {
      const { toDataURL } = await import("qrcode");
      return toDataURL(url, CHECK_IN_QR_RENDER);
    },
    staleTime: Infinity,
    retry: false,
  });

  if (!qr) {
    return (
      <Skeleton
        className={cn("aspect-square rounded-none bg-white/10", className)}
      />
    );
  }

  return (
    // eslint-disable-next-line @next/next/no-img-element
    <img
      src={qr}
      alt="Check-in QR code"
      className={cn("bg-white object-contain", className)}
    />
  );
}
