import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const REPO = fileURLToPath(new URL("../..", import.meta.url));

// The commands a page gives for copying the mod, run as written. The clone is this
// checkout, and the app is not here to check the result.
function install(page, home) {
  const text = readFileSync(join(REPO, page), "utf8");
  const block = [...text.matchAll(/```bash\n([^]*?)```/g)].map(m => m[1]).find(b => b.includes("cp -R"));
  assert.ok(block, `${page} has no commands that copy the mod`);
  const lines = block.split("\n").filter(line => !/^(git clone|herdr-app check) /.test(line));
  symlinkSync(REPO, join(home, "bermuda"));
  return spawnSync("sh", ["-c", lines.join("\n")], { cwd: home, env: { PATH: process.env.PATH, HOME: home }, encoding: "utf8" });
}

for (const page of ["README.md", "herdr-mods/README.md"]) {
  for (const [state, folder] of [["the app has never been opened", ""], ["the app has no mods folder", ".config/herdr-app"], ["there are other mods", ".config/herdr-app/mods/other"]]) {
    test(`${page} installs the mod when ${state}`, t => {
      const home = mkdtempSync(join(tmpdir(), "bermuda-install-"));
      t.after(() => rmSync(home, { recursive: true, force: true }));
      mkdirSync(join(home, folder), { recursive: true });
      const { status, stderr } = install(page, home);
      const mods = join(home, ".config/herdr-app/mods");
      assert.equal(status, 0, stderr);
      assert.ok(existsSync(join(mods, "bermuda/mod.json")), "no mods/bermuda/mod.json");
      assert.ok(!existsSync(join(mods, "main.js")), "the mod's files are loose in mods/");
    });
  }
}
