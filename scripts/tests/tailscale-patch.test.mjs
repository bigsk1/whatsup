import assert from 'node:assert/strict';
import { cp, mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import test from 'node:test';
import { digest, moduleTreeInventory } from '../lib/materialized-module.mjs';
import { ensureTailscalePatch, verifyTailscaleDefinition, verifyTailscalePatch } from '../lib/tailscale-patch.mjs';
import { assertReviewedGoGraph, within } from '../lib/workflow.mjs';

const root = fileURLToPath(new URL('../../', import.meta.url));
const names = ['derp.go', 'endpoint.go', 'magicsock.go', 'magicsock_test.go'].map((name) => `wgengine/magicsock/${name}`);
const pins = JSON.parse(await readFile(path.join(root, 'config/toolchain.json'), 'utf8')).reviewedGoPins;

async function fixture(t, { unreviewedPath = false } = {}) {
  const directory = await mkdtemp(path.join(os.tmpdir(), 'whatsup-tailscale-patch-'));
  t.after(async () => { assert.ok(within(os.tmpdir(), directory)); await rm(directory, { recursive: true, force: true }); });
  for (const name of ['config', 'third_party/patches', 'pristine/wgengine/magicsock']) await mkdir(path.join(directory, name), { recursive: true });
  for (const name of ['go.mod', 'go.sum']) await cp(path.join(root, name), path.join(directory, name));
  const pristine = path.join(directory, 'pristine');
  const candidate = path.join(directory, 'candidate');
  await writeFile(path.join(pristine, 'go.mod'), 'module tailscale.com\n\ngo 1.27.4\n');
  await writeFile(path.join(pristine, 'wgengine/magicsock/untouched.go'), 'package magicsock\n// fixture\n');
  for (const name of names) await writeFile(path.join(pristine, name), 'package magicsock\n// fixture\n');
  await cp(pristine, candidate, { recursive: true });
  const patchedNames = unreviewedPath ? [...names.slice(0, -1), 'wgengine/magicsock/untouched.go'] : names;
  const hunks = [];
  for (const name of patchedNames) {
    hunks.push(`--- a/${name}\n+++ b/${name}\n@@ -1,2 +1,2 @@\n package magicsock\n-// fixture\n+// reviewed fixture\n`);
    await writeFile(path.join(candidate, name), 'package magicsock\n// reviewed fixture\n');
  }
  const tree = (location) => { const { sha256, count, size } = moduleTreeInventory(location); return { sha256, count, size }; };
  const patch = hunks.join('');
  const manifest = JSON.parse(await readFile(path.join(root, 'config/tailscale-patch.json'), 'utf8'));
  manifest.upstreamTree = tree(pristine);
  manifest.patchedTree = tree(candidate);
  manifest.patch.sha256 = digest(patch);
  manifest.patch.size = Buffer.byteLength(patch);
  await writeFile(path.join(directory, manifest.patch.path), patch);
  await writeFile(path.join(directory, 'config/tailscale-patch.json'), JSON.stringify(manifest));
  const spawn = (_executable, args, options) => {
    assert.deepEqual(args, ['mod', 'download', '-json', `${manifest.module}@${manifest.version}`]);
    assert.equal(options.env.GOSUMDB, 'sum.golang.org');
    assert.equal(options.env.GONOSUMDB, 'none');
    assert.equal(options.env.GOWORK, 'off');
    return { status: 0, stdout: JSON.stringify({ Path: manifest.module, Version: manifest.version,
      Sum: manifest.upstreamSum, GoModSum: manifest.upstreamGoModSum, Dir: pristine }) };
  };
  return { directory, manifest, pristine, destination: path.join(directory, manifest.replacement), spawn };
}

test('Tailscale is materialized from the authenticated source inventory and then stays frozen', async (t) => {
  const value = await fixture(t);
  const approval = ensureTailscalePatch(value.directory, { spawn: value.spawn });
  assert.equal(approval.treeSHA256, value.manifest.patchedTree.sha256);
  assert.equal((await readFile(path.join(value.destination, names[0]), 'utf8')).includes('// reviewed fixture'), true);
  const graph = Object.entries(pins).map(([name, version]) => `${name} ${version}${name === 'tailscale.com' ? ` => ${approval.path}` : ''}`).join('\n');
  assertReviewedGoGraph(graph, pins, approval);
  assert.throws(() => assertReviewedGoGraph(graph, pins, { ...approval }), /moved or was replaced/);
  ensureTailscalePatch(value.directory, { spawn() { assert.fail('verified materialization must stay frozen'); } });
  const extra = path.join(value.destination, 'extra.go');
  await writeFile(extra, 'package tailscale\n');
  assert.throws(() => verifyTailscalePatch(value.directory), /changed or unsafe/);
  assert.throws(() => ensureTailscalePatch(value.directory, { spawn() { assert.fail('changed source must be preserved'); } }), /changed or unsafe/);
  assert.equal(await readFile(extra, 'utf8'), 'package tailscale\n');
});

test('Tailscale setup refuses changed cache bytes, missing pin rows and edits outside the reviewed paths', async (t) => {
  const value = await fixture(t);
  const file = path.join(value.pristine, names[0]);
  await writeFile(file, 'package magicsock\n// unreviewed change\n');
  assert.throws(() => ensureTailscalePatch(value.directory, { spawn: value.spawn }), /changed or unsafe/);
  const sum = path.join(value.directory, 'go.sum');
  await writeFile(sum, (await readFile(sum, 'utf8')).split('\n').filter((line) => !line.startsWith('tailscale.com ')).join('\n'));
  assert.throws(() => verifyTailscaleDefinition(value.directory), /changed or unsafe/);

  const other = await fixture(t, { unreviewedPath: true });
  assert.throws(() => ensureTailscalePatch(other.directory, { spawn: other.spawn }), /changed or unsafe/);
  await assert.rejects(readFile(path.join(other.destination, 'go.mod')), /ENOENT/);
});
