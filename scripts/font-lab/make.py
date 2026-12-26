"""Throwaway, test/ios-shots branch only: versions of Archivo that differ in one
thing each, and a page that draws and measures them in iOS Safari."""
import importlib.util
import json
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.dont_write_bytecode = True
spec = importlib.util.spec_from_file_location("subset_fonts", HERE.parent / "fonts/subset.py")
lab = importlib.util.module_from_spec(spec)
sys.modules["subset_fonts"] = lab
spec.loader.exec_module(lab)

face = lab.FACES[0]
OUT = HERE / "page"
OUT.mkdir(exist_ok=True)
limited = lab.limit_axes(face)


def build(slug, change_options=None, change_font=None, data=limited):
    """The site's own cut, with one thing changed."""

    original = lab.subset.Subsetter

    def subsetter(o):
        if change_options:
            change_options(o)
        return original(o)

    lab.subset.Subsetter = subsetter
    try:
        font = lab.cut(face, data, lab.ASCII)
    finally:
        lab.subset.Subsetter = original
    if change_font:
        change_font(font)
    (OUT / f"{slug}.woff2").write_bytes(lab.to_bytes(font))


def keep_stat(o):
    o.drop_tables = [t for t in o.drop_tables if t != "STAT"]
    o.name_IDs = ["*"]


def drop(tag):
    def change(font):
        del font[tag]

    return change


def no_instances(font):
    font["fvar"].instances = []


def rename(font):
    for record in font["name"].names:
        record.string = record.toUnicode().replace("Archivo", "Buzzsans")


build("current")
build("stat", keep_stat)
build("no-avar", None, drop("avar"))
build("no-hvar", None, drop("HVAR"))
build("no-instances", None, no_instances)
build("renamed", None, rename)
build("all-widths", None, None, (lab.SOURCE / face.source).read_bytes())
(OUT / "original.ttf").write_bytes((lab.SOURCE / face.source).read_bytes())

BOTH = "font-weight:100 900;font-stretch:100% 125%;"
WEIGHT = "font-weight:100 900;"
cases = [
    ["current", "current.woff2", BOTH],
    ["stat", "stat.woff2", BOTH],
    ["no-avar", "no-avar.woff2", BOTH],
    ["no-hvar", "no-hvar.woff2", BOTH],
    ["no-instances", "no-instances.woff2", BOTH],
    ["renamed", "renamed.woff2", BOTH],
    ["all-widths", "all-widths.woff2", BOTH],
    ["original", "original.ttf", BOTH],
    ["css-no-stretch", "current.woff2", WEIGHT],
    ["css-no-ranges", "current.woff2", ""],
]
css = "".join(
    f'@font-face{{font-family:"{n}";src:url("{f}");{d}}}' for n, f, d in cases
)
page = """<!doctype html><meta name=viewport content="width=device-width">
<style>%s body{font:12px -apple-system;margin:8px} p{margin:0 0 6px} b{font-size:22px;margin-right:10px;white-space:nowrap}</style>
<div id=out></div><script>
const cases = %s;
const styles = [[400,100],[600,100],[700,100],[900,100],[900,125]];
(async () => {
  const result = {};
  for (const name of cases) {
    const p = document.createElement("p");
    p.append(name, document.createElement("br"));
    result[name] = [];
    for (const [w, s] of styles) {
      let loaded = "";
      try { loaded = (await document.fonts.load(`${w} 22px "${name}"`)).length; } catch (e) { loaded = String(e); }
      const b = document.createElement("b");
      b.textContent = "HaMn";
      b.style.cssText = `font-family:"${name}";font-weight:${w};font-stretch:${s}%%`;
      p.append(b);
      result[name].push([b, loaded]);
    }
    out.append(p);
  }
  await document.fonts.ready;
  await new Promise((r) => setTimeout(r, 1500));
  for (const name of cases)
    result[name] = result[name].map(([b, l]) => l + ":" + b.getBoundingClientRect().width.toFixed(1)).join("  ");
  await fetch("/report", { method: "POST", body: JSON.stringify(result) });
})();
</script>""" % (css, json.dumps([c[0] for c in cases]))
(OUT / "index.html").write_text(page, encoding="utf-8", newline="\n")
