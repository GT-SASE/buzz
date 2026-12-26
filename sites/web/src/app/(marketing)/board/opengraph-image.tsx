import { renderShareCard } from "~/lib/share-card";

export const alt = "Board | SASE at Georgia Tech";
export const size = { width: 1200, height: 630 };
export const contentType = "image/png";

export default function OpengraphImage() {
  return renderShareCard({
    label: "Board",
    title: "Board",
    subtitle: "Elected each spring.",
  });
}
