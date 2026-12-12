"use client";

import { useQuery } from "@tanstack/react-query";

import {
  CHECK_IN_QR_RENDER,
  checkInQrKey,
  checkInQrUrl,
  qrSvgSrc,
} from "~/app/portal/_lib/check-in-qr";
import { Skeleton } from "~/components/ui/skeleton";
import { site } from "~/data/site";
import { cn } from "~/lib/utils";

export function CheckInQr({
  code,
  className,
}: {
  code: string;
  className?: string;
}) {
  const url = checkInQrUrl(site.url, code);
  // The SVG is a pure function of `url`, so it is never stale and never
  // refetched. A door page's server render has already drawn the one for the
  // code it sent (see `seedDoorQr`), and it arrives hydrated: the QR is in the
  // first HTML and the `qrcode` chunk is never fetched. Only a code the server
  // did not draw (one an officer just revoked, or one Go could not give at
  // render) is drawn here, and the library loads then.
  const { data: svg } = useQuery({
    queryKey: checkInQrKey(url),
    queryFn: async () => {
      const { toString } = await import("qrcode");
      return toString(url, CHECK_IN_QR_RENDER);
    },
    staleTime: Infinity,
    retry: false,
  });

  if (!svg) {
    return (
      <Skeleton
        className={cn("aspect-square rounded-none bg-white/10", className)}
      />
    );
  }

  return (
    // eslint-disable-next-line @next/next/no-img-element
    <img
      src={qrSvgSrc(svg)}
      alt="Check-in QR code"
      className={cn("bg-white object-contain", className)}
    />
  );
}
