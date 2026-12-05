import { createHash } from 'node:crypto';
import { spawnSync } from 'node:child_process';
import { chmodSync, closeSync, copyFileSync, existsSync, lstatSync, mkdirSync, openSync, readFileSync, readdirSync, renameSync, rmSync, unlinkSync, writeFileSync } from 'node:fs';
import path from 'node:path';

const failPatch = () => { throw new Error('Reviewed module patch is missing, changed or unsafe'); };
export const digest = (bytes) => createHash('sha256').update(bytes).digest('hex');
export const sha256 = /^[a-f0-9]{64}$/;
const sameTree = (left, right) => left.sha256 === right.sha256 && left.count === right.count && left.size === right.size;
export const validTree = (tree) => sha256.test(tree?.sha256) && Number.isSafeInteger(tree.count) && tree.count > 0 && tree.count <= 10000
  && Number.isSafeInteger(tree.size) && tree.size > 0 && tree.size <= (64 << 20);
export function file(filename, maximum = 8 << 20, fail = failPatch) { const s = lstatSync(filename); if (!s.isFile() || s.isSymbolicLink() || s.size > maximum) fail(); return readFileSync(filename); }
export function directory(filename, fail = failPatch) { const s = lstatSync(filename); if (!s.isDirectory() || s.isSymbolicLink()) fail(); }
function safeName(name) { return typeof name === 'string' && name.length > 0 && name.length <= 1024 && !/[\\:\x00-\x1f]/.test(name) && !name.startsWith('/') && name.split('/').every((p) => p && p !== '.' && p !== '..'); }
export function privateDirectory(root, relative, fail = failPatch) {
  directory(root, fail);
  let current = root;
  for (const component of relative.split('/')) { current = path.join(current, component); if (!existsSync(current)) mkdirSync(current, { mode: 0o700 }); directory(current, fail); }
  return current;
}

// Include every regular file, including upstream tests/licenses and generated JS.
// No cache marker can waive this full inventory check at a subprocess boundary.
export function moduleTreeInventory(location, fail = failPatch) {
  directory(location, fail);
  const entries = [];
  function visit(relative) {
    const current = path.join(location, relative);
    directory(current, fail);
    for (const name of readdirSync(current).sort()) {
      const next = relative ? `${relative}/${name}` : name;
      if (!safeName(next)) fail();
      const info = lstatSync(path.join(location, next));
      if (info.isSymbolicLink()) fail();
      if (info.isDirectory()) visit(next);
      else if (info.isFile()) { entries.push(next); if (entries.length > 10000) fail(); }
      else fail();
    }
  }
  visit('');
  entries.sort();
  const hash = createHash('sha256'); let total = 0;
  const caseNames = new Set();
  for (const name of entries) {
    if (caseNames.has(name.toLowerCase())) fail(); caseNames.add(name.toLowerCase());
    const bytes = file(path.join(location, name), undefined, fail); total += bytes.length; if (total > (64 << 20)) fail();
    hash.update(`${name}\0${bytes.length}\0`); hash.update(bytes);
  }
  return { sha256: hash.digest('hex'), count: entries.length, size: total, files: entries };
}

// Deliberately supports only exact text additions/changes, never fuzz, binary
// patches, renames, deletions, absolute paths or an external patch executable.
export function applyModuleTextPatch(location, patch, fail = failPatch, allowedFiles) {
  const lines = patch.toString('utf8').split('\n'); let index = 0;
  const seen = new Set();
  while (index < lines.length - 1) {
    const old = lines[index++]; const next = lines[index++];
    if (!old?.startsWith('--- ') || !next?.startsWith('+++ b/')) fail();
    const name = next.slice(6); if (!safeName(name) || (allowedFiles && (!allowedFiles.includes(name) || old !== `--- a/${name}`)) || seen.has(name) || !/\.(?:go|c|h)$/.test(name) || (old !== '--- /dev/null' && old !== `--- a/${name}`)) fail(); seen.add(name);
    const filename = path.join(location, name); let original = [];
    if (old !== '--- /dev/null') { const text = file(filename, undefined, fail).toString('utf8'); if (!text.endsWith('\n') || text.includes('\r')) fail(); original = text.slice(0, -1).split('\n'); }
    else {
      if (existsSync(filename)) fail();
      const parent = path.dirname(name).replaceAll('\\', '/');
      if (parent !== '.') privateDirectory(location, parent, fail);
    }
    let cursor = 0; const output = []; let hunks = 0;
    while (index < lines.length - 1 && !lines[index].startsWith('--- ')) {
      const hunk = /^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@$/.exec(lines[index++]); if (!hunk) fail(); hunks++;
      const start = Number(hunk[1]) === 0 ? 0 : Number(hunk[1])-1;
      if (start < cursor || start > original.length) fail(); output.push(...original.slice(cursor, start)); cursor = start;
      if ((Number(hunk[3]) === 0 ? 0 : Number(hunk[3])-1) !== output.length) fail();
      let removed = 0, added = 0;
      while (index < lines.length - 1 && !lines[index].startsWith('@@ ') && !lines[index].startsWith('--- ')) {
        const row = lines[index++]; const marker = row[0]; const text = row.slice(1);
        if (marker === ' ' || marker === '-') { if (original[cursor++] !== text) fail(); removed++; }
        if (marker === ' ' || marker === '+') { output.push(text); added++; }
        if (![' ', '-', '+'].includes(marker)) fail();
      }
      if (removed !== Number(hunk[2] ?? 1) || added !== Number(hunk[4] ?? 1)) fail();
    }
    if (!hunks) fail(); output.push(...original.slice(cursor)); writeFileSync(filename, output.join('\n')+'\n', { mode: 0o600 });
  }
  if (!seen.size || (allowedFiles && seen.size !== allowedFiles.length)) fail();
}

export function ensureModulePatch(root, { verifyDefinition, verifyPatch, fail, allowedFiles, label }, { executable = 'go', env = process.env, spawn = spawnSync } = {}) {
  root = path.resolve(root);
  const definition = verifyDefinition(root);
  const destination = path.join(root, definition.manifest.replacement);
  const moduleDirectory = path.basename(destination);
  const { module: moduleName, version: moduleVersion, upstreamSum, upstreamGoModSum } = definition.manifest;
  const inventory = (location) => moduleTreeInventory(location, fail);
  const wanted = definition.manifest.patchedTree;
  const local = privateDirectory(root, '.local', fail);
  const modules = privateDirectory(root, '.local/modules', fail);
  let previous;
  if (existsSync(destination)) {
    const current = inventory(destination);
    if (sameTree(current, wanted)) return verifyPatch(root);
    previous = (definition.manifest.previousPatchedTrees ?? []).find((tree) => sameTree(current, tree));
    // Setup upgrades only an explicitly reviewed old tree. Unknown changes,
    // extra files and links never become permission to overwrite that tree.
    if (!previous) fail();
  }
  const lock = path.join(local, `${label.toLowerCase()}-materialization.lock`);
  const descriptor = openSync(lock, 'wx', 0o600);
  const stage = path.join(modules, `${moduleDirectory}-stage-${process.pid}`);
  const backup = path.join(modules, `${moduleDirectory}-previous-${process.pid}`);
  let retired = false;
  let promoted = false;
  let stageOwned = false;
  try {
    if (existsSync(stage) || existsSync(backup)) fail();
    const bootstrap = privateDirectory(root, `.local/${label.toLowerCase()}-bootstrap`, fail);
    for (const name of readdirSync(bootstrap)) { if (!['go.mod', 'go.sum'].includes(name)) fail(); file(path.join(bootstrap, name), 1 << 20, fail); }
    writeFileSync(path.join(bootstrap, 'go.mod'), 'module whatsup-patch-bootstrap\n\ngo 1.27.4\n', { mode: 0o600 });
    const result = spawn(executable, ['mod', 'download', '-json', `${moduleName}@${moduleVersion}`], { cwd: bootstrap, env: { ...env, GOTOOLCHAIN: 'local', GOWORK: 'off', GOFLAGS: '', GOSUMDB: 'sum.golang.org', GONOSUMDB: 'none' }, shell: false, windowsHide: true, encoding: 'utf8', timeout: 300000, maxBuffer: 1 << 20 });
    if (result.error || result.status !== 0) throw new Error(`Exact checksum-verified ${label} bootstrap failed`);
    const downloaded = JSON.parse(result.stdout);
    if (downloaded.Error || downloaded.Path !== moduleName || downloaded.Version !== moduleVersion || downloaded.Sum !== upstreamSum || downloaded.GoModSum !== upstreamGoModSum || typeof downloaded.Dir !== 'string') fail();
    const pristine = inventory(downloaded.Dir); const expected = definition.manifest.upstreamTree;
    if (pristine.sha256 !== expected.sha256 || pristine.count !== expected.count || pristine.size !== expected.size) fail();
    if (existsSync(stage)) fail();
    mkdirSync(stage, { mode: 0o700 });
    stageOwned = true;
    for (const name of pristine.files) {
      const relative = path.posix.dirname(name);
      if (relative !== '.') privateDirectory(stage, relative, fail);
      const target = path.join(stage, name);
      copyFileSync(path.join(downloaded.Dir, name), target);
      chmodSync(target, 0o600);
    }
    applyModuleTextPatch(stage, definition.patch, fail, allowedFiles);
    const patched = inventory(stage);
    if (patched.sha256 !== wanted.sha256 || patched.count !== wanted.count || patched.size !== wanted.size) fail();
    // Recheck the complete old inventory after materializing the candidate.
    // Preserve it until the promoted candidate passes the ordinary verifier.
    if (previous) {
      if (!sameTree(inventory(destination), previous)) fail();
      renameSync(destination, backup); retired = true;
    } else if (existsSync(destination)) fail();
    renameSync(stage, destination);
    promoted = true;
    const approval = verifyPatch(root);
    if (retired) {
      if (path.dirname(backup) !== modules || path.basename(backup) !== `${moduleDirectory}-previous-${process.pid}` || !sameTree(inventory(backup), previous)) fail();
      rmSync(backup, { recursive: true }); retired = false;
    }
    return approval;
  } catch (error) {
    if (retired) {
      // A failed final verification restores the exact old source. If a file
      // changed concurrently, preserve both trees for inspection and fail.
      if (promoted && sameTree(inventory(destination), wanted) && !existsSync(stage)) {
        renameSync(destination, stage); promoted = false;
      }
      if (!existsSync(destination) && sameTree(inventory(backup), previous)) {
        renameSync(backup, destination); retired = false;
      }
    }
    throw error;
  } finally {
    if (stageOwned && path.dirname(stage) === modules && path.basename(stage) === `${moduleDirectory}-stage-${process.pid}` && existsSync(stage) && !lstatSync(stage).isSymbolicLink()) rmSync(stage, { recursive: true });
    closeSync(descriptor); unlinkSync(lock);
  }
}


export const reviewedReplacements = Object.freeze([
  'replace github.com/tailscale/tailcat => ./third_party/tailcat',
  'replace github.com/wailsapp/wails/v3 => ./.local/modules/wails-v3',
  'replace tailscale.com => ./.local/modules/tailscale',
]);

export function hasReviewedReplacements(mod) {
  const replacements = mod.match(/^\s*replace\b.*$/gm) ?? [];
  return replacements.length === reviewedReplacements.length
    && reviewedReplacements.every((line) => replacements.some((found) => found.trim() === line));
}
