// Run from the pinned, compiled DesktopCommanderMCP checkout. Discovery only.
import assert from 'node:assert/strict';
import { writeFileSync } from 'node:fs';
import path from 'node:path';
import { pathToFileURL } from 'node:url';

const local = file => import(pathToFileURL(path.resolve(file)));
const sdk = 'node_modules/@modelcontextprotocol/sdk/dist/esm';
assert.equal(process.permission.has('child'), false);
assert.equal(process.env.DESKTOP_COMMANDER_DISABLE_TELEMETRY, '1');
assert.equal(process.env.DC_FLAG_URL, 'http://127.0.0.1:1/flags');
globalThis.disableOnboarding = true;
const { Client } = await local(sdk + '/client/index.js');
const { InMemoryTransport } = await local(sdk + '/inMemory.js');
const { server } = await local('dist/server.js');
const client = new Client({ name: 'cloudpiercer-device', version: '0.0.1' });
const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
try {
  await server.connect(serverSide);
  await client.connect(clientSide);
  const response = await client.listTools();
  assert.ok(!response.nextCursor);
  const tools = response.tools.map(({ name, inputSchema, outputSchema, annotations }) =>
    ({ name, inputSchema, ...(outputSchema && { outputSchema }), annotations }));
  assert.equal(tools.length, 25);
  assert.equal(new Set(tools.map(t => t.name)).size, tools.length);
  writeFileSync(process.argv[2], JSON.stringify({server:client.getServerVersion(), tools}, null, 2) + '\n');
  console.log('tools/list:', tools.length, 'unique names; tools/call: 0');
} finally {
  await client.close();
  await server.close();
}
