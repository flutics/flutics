#!/usr/bin/env node
// Run the flutics-server binary from the optional dependency that matches this
// platform (the esbuild layout: the main package is a shim, the binary lives in
// @flutics/flutics-server-<os>-<arch>).
"use strict";

const path = require("path");
const { spawnSync } = require("child_process");

const NAME = "flutics-server";
const SUPPORTED = [
  "linux-x64",
  "linux-arm64",
  "darwin-x64",
  "darwin-arm64",
  "win32-x64",
  "win32-arm64",
];

function resolveBinary() {
  const key = `${NAME}-${process.platform}-${process.arch}`;
  const file = process.platform === "win32" ? `${NAME}.exe` : NAME;
  try {
    return path.join(
      path.dirname(require.resolve(`@flutics/${key}/package.json`)),
      "bin",
      file,
    );
  } catch (err) {
    console.error(
      `flutics-server: no binary for ${process.platform}-${process.arch}; supported: ${SUPPORTED.join(", ")}`,
    );
    process.exit(1);
  }
}

const result = spawnSync(resolveBinary(), process.argv.slice(2), {
  stdio: "inherit",
});
if (result.error) {
  console.error(`flutics-server: ${result.error.message}`);
  process.exit(1);
}
if (result.signal) {
  process.kill(process.pid, result.signal);
}
process.exit(result.status === null ? 1 : result.status);
