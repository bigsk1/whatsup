import path from 'node:path';
import {
  digest, directory, ensureModulePatch, file, hasReviewedReplacements, moduleTreeInventory, sha256, validTree,
} from './materialized-module.mjs';

const moduleName = 'tailscale.com';
const moduleVersion = 'v1.105.0-pre.0.20261013225543-fb79793d99f5';
export const tailscaleReplacementPath = './.local/modules/tailscale';
const upstreamSum = 'h1:LDOp01qRD9ZWKk3BOKTM6nHdmMtWo+sz7Q+j6au9YBU=';
const upstreamGoModSum = 'h1:cwBO6r4TAtlbDIdnDFJZeJ20bSBW10lbKm/dyLC73Ic=';
const patchPath = 'third_party/patches/tailscale-direct-traffic.patch';
const changedFiles = ['derp.go', 'endpoint.go', 'magicsock.go', 'magicsock_test.go'].map((name) => `wgengine/magicsock/${name}`);
const verified = new WeakSet();

function fail() {
  throw new Error('Reviewed Tailscale direct traffic patch is missing, changed or unsafe. Review its patch and manifest before continuing.');
}

export function verifyTailscaleDefinition(root, { checkSums = true } = {}) {
  try {
    for (const name of ['', 'config', 'third_party', 'third_party/patches']) directory(path.join(root, name), fail);
    const manifestBytes = file(path.join(root, 'config/tailscale-patch.json'), 16 << 10, fail);
    const m = JSON.parse(manifestBytes.toString('utf8'));
    const previous = m.previousPatchedTrees;
    if (m.schemaVersion !== 1 || m.module !== moduleName || m.version !== moduleVersion || m.patchVersion !== 3
        || m.replacement !== tailscaleReplacementPath || m.upstreamSum !== upstreamSum || m.upstreamGoModSum !== upstreamGoModSum
        || m.purpose !== 'allow_discovery_without_relaying_wireguard_packets'
        || !validTree(m.upstreamTree) || !validTree(m.patchedTree) || m.upstreamTree.count !== m.patchedTree.count
        || !Array.isArray(previous) || previous.length !== 2
        || previous.some((tree, index) => !validTree(tree) || tree.patchVersion !== index + 1 || tree.sha256 === m.patchedTree.sha256)
        || previous[0].sha256 === previous[1].sha256 || m.patch?.path !== patchPath || !sha256.test(m.patch.sha256)
        || !Number.isSafeInteger(m.patch.size) || m.patch.size < 1 || m.patch.size > (16 << 10)) fail();
    const patch = file(path.join(root, patchPath), 16 << 10, fail);
    if (patch.length !== m.patch.size || digest(patch) !== m.patch.sha256) fail();
    const mod = file(path.join(root, 'go.mod'), 1 << 20, fail).toString('utf8');
    if (!hasReviewedReplacements(mod) || !mod.split(/\r?\n/).some((line) => line.trim() === `${moduleName} ${moduleVersion}`)) fail();
    if (checkSums) {
      const sums = file(path.join(root, 'go.sum'), 1 << 20, fail).toString('utf8').split(/\r?\n/);
      if (!sums.includes(`${moduleName} ${moduleVersion} ${upstreamSum}`)
          || !sums.includes(`${moduleName} ${moduleVersion}/go.mod ${upstreamGoModSum}`)) fail();
    }
    return { manifest: m, manifestSHA256: digest(manifestBytes), patch };
  } catch { fail(); }
}

export function verifyTailscalePatch(root) {
  try {
    const { manifest, manifestSHA256 } = verifyTailscaleDefinition(root);
    for (const name of ['.local', '.local/modules', '.local/modules/tailscale']) directory(path.join(root, name), fail);
    const location = path.join(root, tailscaleReplacementPath);
    const tree = moduleTreeInventory(location, fail);
    const expected = manifest.patchedTree;
    if (tree.sha256 !== expected.sha256 || tree.count !== expected.count || tree.size !== expected.size) fail();
    const mod = file(path.join(location, 'go.mod'), 1 << 20, fail).toString('utf8');
    if (!/^module tailscale\.com\r?$/m.test(mod) || /^\s*replace\b/m.test(mod)) fail();
    const approval = Object.freeze({ module: moduleName, version: moduleVersion, path: tailscaleReplacementPath, root: path.resolve(root),
      patchVersion: manifest.patchVersion, manifestSHA256, treeSHA256: tree.sha256 });
    verified.add(approval);
    return approval;
  } catch { fail(); }
}

export function ensureTailscalePatch(root, options) {
  return ensureModulePatch(root, {
    verifyDefinition: verifyTailscaleDefinition, verifyPatch: verifyTailscalePatch,
    fail, allowedFiles: changedFiles, label: 'Tailscale',
  }, options);
}

export function isVerifiedTailscalePatch(value) {
  return value !== null && typeof value === 'object' && verified.has(value);
}

export function isApprovedTailscaleReplacement(module, version, target, approval) {
  return isVerifiedTailscalePatch(approval) && module === approval.module && version === approval.version && target === approval.path;
}
