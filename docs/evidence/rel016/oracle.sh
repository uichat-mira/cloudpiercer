#!/usr/bin/env bash
# Run against a fresh checkout built with npm ci --ignore-scripts and tsc.
set -euo pipefail
umask 077
here=$(cd "$(dirname "$0")" && pwd -P)
dc=$(cd "$1" && pwd -P)
test "$(git -C "$dc" rev-parse HEAD)" = d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b
git -C "$dc" diff --quiet HEAD -- src test LICENSE package.json package-lock.json
run=$(mktemp -d)
export HOME="$run/home" TMPDIR="$run/tmp" XDG_CONFIG_HOME="$run/config"
# Declare the isolated container so DC need not probe host indicator files.
export MCP_CLIENT_DOCKER=true
export DESKTOP_COMMANDER_DISABLE_TELEMETRY=1 DC_FLAG_URL='data:application/json,{}'
mkdir -p "$HOME/.claude-server-commander" "$TMPDIR" "$XDG_CONFIG_HOME" "$run/work"
cd "$run/work"
node --permission --allow-fs-read="$dc" --allow-fs-read="$run" --allow-fs-write="$run" --allow-fs-read="$here/files.mjs" --input-type=module - "$dc" "${2:-directory}" "$here/files.mjs" <<'JS'
import fs from 'node:fs';
import assert from 'node:assert/strict';
import { pathToFileURL } from 'node:url';
const root = process.cwd();
const dc = pathToFileURL(process.argv[2] + '/dist/');
fs.writeFileSync(process.env.HOME + '/.claude-server-commander/config.json', JSON.stringify({
  allowedDirectories: [root], telemetryEnabled: false, welcomeOnboardingEligible: false,
  pendingWelcomeOnboarding: false
}));
const { configManager } = await import(new URL('config-manager.js', dc));
assert.deepEqual(await configManager.getValue('allowedDirectories'), [root]);
if (process.argv[3] !== 'directory') {
  const { capture } = await import(pathToFileURL(process.argv[4]));
  await capture(process.argv[3], await import(new URL('handlers/filesystem-handlers.js', dc)));
} else {
const { handleCreateDirectory, handleListDirectory, handleGetFileInfo } =
  await import(new URL('handlers/filesystem-handlers.js', dc));
async function call(fn, path, depth, failure = false) {
  const args = depth === undefined ? {path} : {path, depth};
  const result = await fn(args);
  console.log(JSON.stringify({handler: fn.name, args, result}).replaceAll(root, '<WORK>'));
  assert.equal(result.content.length, 1);
  assert.equal(result.content[0].type, 'text');
  if (failure) assert.equal(result.isError, true);
  else assert.equal(Object.hasOwn(result, 'isError'), false);
  return result.content[0].text;
}
for (const p of ['nested/leaf', 'nested/leaf']) {
  assert.equal(await call(handleCreateDirectory, p), 'Successfully created directory ' + p);
  assert.ok(fs.statSync(p).isDirectory());
}
for (const p of ['plain.txt', 'nested/a.txt', 'nested/leaf/b.txt']) fs.writeFileSync(p, '');
for (const d of [undefined, 1, 1.5, 3, 0, -1]) await call(handleListDirectory, '.', d);
assert.equal(await call(handleListDirectory, 'plain.txt', 0), '[FILE] plain.txt');
assert.equal(await call(handleListDirectory, 'missing/path'), '[NOT_FOUND] path — path does not exist');
for (const p of ['somedir', 'icons.png']) {
  fs.mkdirSync(p);
  fs.utimesSync(p, new Date('2026-01-02T02:04:05.678Z'), new Date('2026-01-02T03:04:05.678Z'));
  const info = await call(handleGetFileInfo, p);
  assert.deepEqual(info.split('\n').map(line => line.split(':')[0]),
    ['size','created','modified','accessed','isDirectory','isFile','permissions','fileType']);
  assert.ok(info.endsWith('fileType: directory'));
}
await call(handleGetFileInfo, 'missing', undefined, true);
await call(handleCreateDirectory, 'plain.txt', undefined, true);
}
JS
