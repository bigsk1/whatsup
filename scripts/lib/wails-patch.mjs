import { createHash } from 'node:crypto';
import { spawnSync } from 'node:child_process';
import { existsSync, readdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { verifyTailcatPatch } from './tailcat-patch.mjs';
import {
  applyModuleTextPatch, digest, directory as regularDirectory, ensureModulePatch, file as regularFile,
  hasReviewedReplacements, moduleTreeInventory, privateDirectory as ensurePrivateDirectory, sha256, validTree,
} from './materialized-module.mjs';
import { verifyTailscaleDefinition } from './tailscale-patch.mjs';

const moduleName = 'github.com/wailsapp/wails/v3';
const moduleVersion = 'v3.1.0';
const replacementPath = './.local/modules/wails-v3';
const upstreamSum = 'h1:ld0AXSicXiTTsIvmTq3qNn9FzCP8vIHRSJdkRLgaAo8=';
const upstreamGoModSum = 'h1:tzDY3W1jzN3ksSqfGalTt7K3PwnGfIqtl+IgIXlXz0I=';
const verified = new WeakSet();
function fail() { throw new Error('Reviewed Wails native patch is missing, changed or unsafe; run npm run setup only after reviewing its patch and manifest.'); }
const file = (filename, maximum) => regularFile(filename, maximum, fail);
const directory = (filename) => regularDirectory(filename, fail);
const privateDirectory = (root, relative) => ensurePrivateDirectory(root, relative, fail);
export const wailsTreeInventory = (location) => moduleTreeInventory(location, fail);

function sourceDefinition(root, checkSums) {
  try {
    root = path.resolve(root); directory(root); directory(path.join(root, 'config')); directory(path.join(root, 'third_party')); directory(path.join(root, 'third_party/patches'));
    const manifestBytes = file(path.join(root, 'config/wails-patch.json'), 128 << 10);
    const m = JSON.parse(manifestBytes.toString('utf8'));
    if (m.schemaVersion !== 1 || m.module !== moduleName || m.version !== moduleVersion || m.patchVersion !== 7 || m.replacement !== replacementPath
      || m.upstreamSum !== upstreamSum || m.upstreamGoModSum !== upstreamGoModSum
      || JSON.stringify(m.purpose) !== JSON.stringify(['native_only_file_drop', 'completed_reader_response', 'minimal_notification_activation', 'native_only_drag_state', 'clipboard_write_failure', 'live_unsaved_permissions', 'linux_page_sound_without_click'])
      || !sha256.test(m.upstreamTree?.sha256) || !sha256.test(m.patchedTree?.sha256)
      || !Number.isSafeInteger(m.upstreamTree?.count) || !Number.isSafeInteger(m.patchedTree?.count)
      || m.upstreamTree.count < 1 || m.patchedTree.count < 1 || m.patchedTree.count > 10000
      || !Number.isSafeInteger(m.upstreamTree?.size) || !Number.isSafeInteger(m.patchedTree?.size)
      || m.upstreamTree.size < 1 || m.patchedTree.size < 1 || m.patchedTree.size > (64 << 20)
      || !Array.isArray(m.previousPatchedTrees) || m.previousPatchedTrees.length > 8
      || m.previousPatchedTrees.some((tree) => !validTree(tree) || !Number.isSafeInteger(tree.patchVersion) || tree.patchVersion < 1 || tree.patchVersion >= m.patchVersion || tree.sha256 === m.patchedTree.sha256)
      || new Set(m.previousPatchedTrees.map((tree) => tree.sha256)).size !== m.previousPatchedTrees.length
      || m.patch?.path !== 'third_party/patches/wails-v3-native.patch' || !sha256.test(m.patch?.sha256)
      || !Number.isSafeInteger(m.patch?.size) || m.patch.size < 1 || m.patch.size > (1 << 20)) fail();
    const patch = file(path.join(root, m.patch.path), 1 << 20);
    if (patch.length !== m.patch.size || digest(patch) !== m.patch.sha256) fail();
    const mod = file(path.join(root, 'go.mod'), 1 << 20).toString('utf8');
    if (!hasReviewedReplacements(mod)
      || !mod.split(/\r?\n/).some((line) => line.trim() === `${moduleName} ${moduleVersion}`)) fail();
    if (checkSums) {
      const sums = file(path.join(root, 'go.sum'), 1 << 20).toString('utf8').split(/\r?\n/);
      if (!sums.includes(`${moduleName} ${moduleVersion} ${upstreamSum}`) || !sums.includes(`${moduleName} ${moduleVersion}/go.mod ${upstreamGoModSum}`)) fail();
    }
    return { manifest: m, manifestSHA256: digest(manifestBytes), patch };
  } catch { fail(); }
}
export function verifyWailsDefinition(root) { return sourceDefinition(root, true); }

export function verifyWailsPatch(root) {
  try {
    const definition = verifyWailsDefinition(root);
    for (const name of ['.local', '.local/modules', '.local/modules/wails-v3']) directory(path.join(root, name));
    const inventory = wailsTreeInventory(path.join(root, replacementPath));
    const expected = definition.manifest.patchedTree;
    if (inventory.sha256 !== expected.sha256 || inventory.count !== expected.count || inventory.size !== expected.size) fail();
    const mod = file(path.join(root, replacementPath, 'go.mod')).toString('utf8');
    if (!/^module github\.com\/wailsapp\/wails\/v3\r?$/m.test(mod) || /^\s*replace\b/m.test(mod)) fail();
    const approval = Object.freeze({ module: moduleName, version: moduleVersion, path: replacementPath, root: path.resolve(root), patchVersion: definition.manifest.patchVersion, manifestSHA256: definition.manifestSHA256, treeSHA256: inventory.sha256 });
    verified.add(approval); return approval;
  } catch { fail(); }
}
export function isVerifiedWailsPatch(value) { return value !== null && typeof value === 'object' && verified.has(value); }
export function isApprovedWailsReplacement(module, version, target, approval) { return isVerifiedWailsPatch(approval) && module === approval.module && version === approval.version && target === approval.path; }


export function applyWailsTextPatch(location, patch) {
  return applyModuleTextPatch(location, patch, fail);
}

export function ensureWailsPatch(root, options) {
  return ensureModulePatch(root, { verifyDefinition: verifyWailsDefinition, verifyPatch: verifyWailsPatch, fail, label: 'Wails' }, options);
}

// Mechanically derived from the committed app graph. Tools keep official module
// identities and cannot silently compile an app-private replacement as a CLI.
export function prepareOfficialToolModule(root) {
  verifyWailsPatch(root);
  const directory = privateDirectory(path.resolve(root), '.local/tool-module');
  const original = file(path.join(root, 'go.mod'), 1 << 20).toString('utf8');
  const mod = original.replace(/^module [^\r\n]+/m, 'module whatsup-official-tools').replace(/^replace [^\r\n]+\r?\n?/gm, '');
  if (/^\s*replace\b/m.test(mod)) fail();
  for (const [name, bytes] of [['go.mod', Buffer.from(mod)], ['go.sum', file(path.join(root, 'go.sum'), 1 << 20)]]) {
    const target = path.join(directory, name); if (existsSync(target)) file(target, 1 << 20); writeFileSync(target, bytes, { mode: 0o600 });
  }
  return directory;
}

export function mergeUpstreamChecksumRows(existing, rows) {
  const selected = new Map();
  for (const row of existing.split(/\r?\n/).filter(Boolean)) {
    const fields = row.split(' '); if (fields.length !== 3 || selected.has(`${fields[0]} ${fields[1]}`)) fail(); selected.set(`${fields[0]} ${fields[1]}`, row);
  }
  for (const row of rows) {
    const fields = row.split(' ');
    if (fields.length !== 3 || !['github.com/tailscale/tailcat', moduleName, 'tailscale.com'].includes(fields[0]) || !/^v\d+\.\d+\.\d+(?:-[A-Za-z0-9.-]+)?(?:\/go\.mod)?$/.test(fields[1]) || !/^h1:[A-Za-z0-9+/]{43}=$/.test(fields[2])) fail();
    const key = `${fields[0]} ${fields[1]}`; if (selected.has(key) && selected.get(key) !== row) fail(); selected.set(key, row);
  }
  return [...selected.values()].sort().join('\n')+'\n';
}

// Explicit update only: tidy legitimately prunes sums for replaced modules.
// Resolve their immutable upstream identities using Go's supported checksum
// verification, then retain authenticated rows before ordinary guards resume.
// Setup/build remain frozen and cannot repair a missing committed checksum.
export function retainReplacementSums(root, pins, { executable = 'go', env = process.env } = {}) {
  const definition = sourceDefinition(root, false);
  const tailscale = verifyTailscaleDefinition(root, { checkSums: false }).manifest;
  const tailcat = verifyTailcatPatch(root, pins);
  const bootstrap = privateDirectory(path.resolve(root), '.local/replacement-sum-bootstrap');
  for (const name of readdirSync(bootstrap)) { if (!['go.mod', 'go.sum'].includes(name)) fail(); file(path.join(bootstrap, name), 1 << 20); }
  writeFileSync(path.join(bootstrap, 'go.mod'), 'module whatsup-replacement-checksums\n\ngo 1.27.4\n', { mode: 0o600 });
  const rows = [];
  for (const identity of [definition.manifest, tailcat, tailscale]) {
    const result = spawnSync(executable, ['mod', 'download', '-json', `${identity.module}@${identity.version}`], { cwd: bootstrap, env: { ...env, GOTOOLCHAIN: 'local', GOWORK: 'off', GOFLAGS: '', GOSUMDB: 'sum.golang.org', GONOSUMDB: 'none' }, shell: false, windowsHide: true, encoding: 'utf8', timeout: 300000, maxBuffer: 1 << 20 });
    if (result.error || result.status !== 0) throw new Error('Authenticated upstream replacement checksum resolution failed');
    const resolved = JSON.parse(result.stdout);
    if (resolved.Path !== identity.module || resolved.Version !== identity.version || resolved.Error || typeof resolved.Sum !== 'string' || typeof resolved.GoModSum !== 'string') fail();
    if (identity.upstreamSum && (resolved.Sum !== identity.upstreamSum || resolved.GoModSum !== identity.upstreamGoModSum)) fail();
    if (identity.module === tailcat.module) {
      const goMod = file(path.join(root, tailcat.path, 'go.mod'));
      const expected = 'h1:'+createHash('sha256').update(`${digest(goMod)}  go.mod\n`).digest('base64');
      if (resolved.GoModSum !== expected) fail();
    }
    rows.push(`${identity.module} ${identity.version} ${resolved.Sum}`, `${identity.module} ${identity.version}/go.mod ${resolved.GoModSum}`);
  }
  const filename = path.join(root, 'go.sum');
  const before = file(filename, 1 << 20).toString('utf8');
  const after = mergeUpstreamChecksumRows(before, rows);
  if (before !== after) writeFileSync(filename, after);
  verifyWailsDefinition(root);
  verifyTailscaleDefinition(root);
}
