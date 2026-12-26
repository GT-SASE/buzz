// Throwaway, test/ios-shots branch only: opens the font page in iOS Safari.
import { $ } from "bun";

const page = `${import.meta.dir}/page`;
let finish = () => {};
Bun.serve({
  port: 4100,
  async fetch(req) {
    const { pathname } = new URL(req.url);
    if (pathname === "/report") {
      finish(await req.json());
      return new Response(null, { status: 204 });
    }
    const file = Bun.file(page + (pathname === "/" ? "/index.html" : pathname));
    return (await file.exists())
      ? new Response(file)
      : new Response(null, { status: 404 });
  },
});

const udid = process.env.IPHONE;
await $`xcrun simctl bootstatus ${udid} -b`.quiet().nothrow();
let report = null;
for (let n = 0; n < 6 && !report; n += 1) {
  const reported = new Promise((done) => (finish = done));
  await $`xcrun simctl openurl ${udid} http://localhost:4100/`
    .quiet()
    .nothrow();
  report = await Promise.race([reported, Bun.sleep(40_000).then(() => null)]);
}
await Bun.sleep(500);
await $`mkdir -p shots`;
await $`xcrun simctl io ${udid} screenshot shots/fonts.png`.quiet().nothrow();
const lines = Object.entries(report ?? { FAILED: "no report" }).map(
  ([name, widths]) => `${name.padEnd(16)} ${widths}`,
);
console.log(lines.join("\n"));
await Bun.write("shots/report.txt", lines.join("\n") + "\n");
process.exit(0);
