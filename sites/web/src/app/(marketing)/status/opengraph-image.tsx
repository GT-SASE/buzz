import { renderShareCard } from "~/lib/share-card";

export const alt = "Status | SASE at Georgia Tech";
export const size = { width: 1200, height: 630 };
export const contentType = "image/png";

export default function OpengraphImage() {
  return renderShareCard({
    label: "Status",
    title: "Site status.",
    subtitle: "Uptime over the last 90 days.",
  });
}
