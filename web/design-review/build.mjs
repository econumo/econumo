import { build } from "vite";
import { readFile, writeFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";
const root = fileURLToPath(new URL(".", import.meta.url));
const result = await build({
  root,
  configFile: false,
  define: { "process.env.NODE_ENV": '"production"' },
  build: {
    write: false,
    lib: {
      entry: root + "review.jsx",
      name: "EconumoReview",
      formats: ["iife"],
    },
  },
});
const script = result[0].output.find((item) => item.type === "chunk").code;
const css = await readFile(root + "review.css", "utf8");
const names = [
  "mobile-home",
  "mobile-menu",
  "mobile-activity",
  "mobile-entry",
  "mobile-budget",
  "01-setup",
  "02-account",
  "03-activity",
  "04-entry",
  "05-budget",
];
const refs = await Promise.all(
  names.map(
    async (name) =>
      "data:image/jpeg;base64," +
      (await readFile(root + "references/" + name + ".jpg")).toString("base64"),
  ),
);
const logo =
  "data:image/svg+xml;base64," +
  (await readFile(root + "wordmark.svg")).toString("base64");
await writeFile(
  root + "index.html",
  `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover"><title>Econumo · Mobile design review</title><style>${css}</style></head><body><div id="root"></div><script>window.assets=${JSON.stringify({ logo, refs })}</script><script>${script.replaceAll("</script", "<\\/script")}</script></body></html>`,
);
