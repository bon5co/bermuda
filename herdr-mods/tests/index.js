// What `node --test herdr-mods/tests/` runs: node takes a folder for a module, and this
// is that module. Every *.test.mjs beside it is part of it.

import { readdirSync } from "node:fs";

const files = readdirSync(new URL(".", import.meta.url)).filter(name => name.endsWith(".test.mjs")).sort();
for (const name of files) await import(new URL(name, import.meta.url));
