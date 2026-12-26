#!/usr/bin/env node
// Builds the slim release package for one release tag: the tracked source that
// `git archive` exports (so the exclusion list lives only in .gitattributes),
// without tests and screenshots, as officer-dashboard-<version>.tar.gz, .zip and
// SHA256SUMS. release-package.yml attaches them to the GitHub Release.
//
//   node scripts/release-package.mjs build --ref vX.Y.Z --out dist (--published <file> | --backfill)
//   node scripts/release-package.mjs build --ref HEAD --out dist --snapshot     (local check)
//   node scripts/release-package.mjs downloads --tag vX.Y.Z < body.md > new-body.md
//
// Before writing anything it checks the release number (checkVersion), that no
// image but EXTRA_IMAGES sits outside web/public, and that the package stays under the size
// ceiling. Links to files the package leaves out are rewritten in the packaged
// Markdown to GitHub URLs at the release tag. Running the tests needs the repository.
// Node standard library only; runs on Linux, macOS and Windows.
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { crc32, deflateRawSync, gzipSync } from 'node:zlib';

export const DEFAULT_REPO = 'cseed-org/officer-dashboard';
export const NAME = 'officer-dashboard';
export const MAX_BYTES = 15 * 1024 * 1024;
const STABLE_TAG = /^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$/;
const EVIDENCE = 'docs/evidence';
// Images and recordings may ship only from web/public, which the app serves, and these: the README's dark logo
// and the club's photos.
const EXTRA_IMAGES = ['docs/images/cseed-logo-white.png', ...['buildher-tall', 'buildher-wide', 'community-tall'].map((name) => `web/design/images/brand/${name}.webp`)];
const IMAGE = /\.(png|apng|jpe?g|gif|webp|avif|bmp|tiff?|ico|svg|heic|mp4|webm|mov)$/i;
const EMBEDDABLE = /\.(png|apng|jpe?g|gif|webp|avif|bmp|svg|mp4|webm|mov)$/i;

const numbers = (tag) => STABLE_TAG.exec(tag).slice(1).map(Number);
const compare = (a, b) => a.map((n, i) => n - b[i]).find((d) => d !== 0) ?? 0;

/**
 * The release number guard. Returns the version when `ref` is a stable vX.Y.Z
 * tag equal to "v" + version.txt, both package.json files carry that version,
 * and it is strictly greater than every other published stable release.
 * `backfill` (a manual run for an older tag) skips only the ordering check;
 * `snapshot` (a local run on an untagged commit) skips the tag checks.
 */
export function checkVersion({ ref, versionTxt, packageJson, webPackageJson, publishedTags, backfill = false, snapshot = false }) {
  if (versionTxt == null) throw new Error('version.txt is missing from the archived commit.');
  const version = versionTxt.trim();
  if (!STABLE_TAG.test(`v${version}`)) throw new Error(`version.txt holds "${version}", not a stable X.Y.Z version.`);
  for (const [file, text] of [['package.json', packageJson], ['web/package.json', webPackageJson]]) {
    if (text == null) throw new Error(`${file} is missing from the archived commit.`);
    const found = JSON.parse(text).version;
    if (found !== version) throw new Error(`${file} has version ${found}, but version.txt has ${version}; release-please keeps them equal.`);
  }
  if (snapshot) return version;
  if (!STABLE_TAG.test(ref)) throw new Error(`"${ref}" is not a stable vX.Y.Z release tag (use --snapshot for a local package of another commit).`);
  if (ref !== `v${version}`) throw new Error(`Tag ${ref} does not match version.txt at that commit, which has ${version}.`);
  if (backfill) return version;
  if (!Array.isArray(publishedTags)) throw new Error('The list of published releases is required (--published <file>), or --backfill for a manual run on an older tag.');
  for (const other of publishedTags.map((tag) => tag.trim())) {
    if (!STABLE_TAG.test(other) || other === ref) continue;
    if (compare(numbers(ref), numbers(other)) <= 0) throw new Error(`${ref} is not greater than the published release ${other}.`);
  }
  return version;
}

/**
 * The repository path a Markdown link target names when the package leaves it out, else null: anything
 * in docs/evidence, and what `leftOut` (a Map of path to "blob" or "tree") lists.
 */
function leftOutTarget(target, file, leftOut) {
  const bare = target.replace(/^<|>$/g, '');
  if (!bare || bare.startsWith('#') || bare.startsWith('//') || /^[a-z][a-z0-9+.-]*:/i.test(bare)) return null;
  const [, raw, suffix] = /^([^?#]*)(.*)$/.exec(bare);
  const resolved = raw.startsWith('/')
    ? path.posix.normalize(raw.slice(1))
    : path.posix.normalize(path.posix.join(path.posix.dirname(file), raw));
  const clean = resolved.replace(/\/$/, '');
  const kind = leftOut?.get(clean);
  if (!kind && clean !== EVIDENCE && !clean.startsWith(`${EVIDENCE}/`)) return null;
  return { resolved, suffix, kind: kind ?? (resolved.endsWith('/') || !path.posix.extname(resolved) ? 'tree' : 'blob') };
}

function leftOutUrl(target, file, { repo, ref, leftOut }, embedded) {
  const hit = leftOutTarget(target, file, leftOut);
  if (!hit) return null;
  return `https://github.com/${repo}/${embedded ? 'raw' : hit.kind}/${ref}/${hit.resolved}${hit.suffix}`;
}

// The `](target "title")` end of [text](target) and ![alt](target). Matching only the end keeps the
// pattern linear; whether the link is an image is read from the text before it (isImage).
const INLINE_TARGET = /\]\([ \t]*(<[^>\n]*>|[^\s()]+)((?:[ \t]+(?:"[^"\n]*"|'[^'\n]*'))?)[ \t]*\)/g;

/** Whether the link whose text ends at `close` (the index of its "]") is an image: its "[" follows a "!". */
function isImage(text, close) {
  let depth = 0;
  for (let i = close; i >= 0 && text[i] !== '\n'; i -= 1) {
    if (text[i] === ']') depth += 1;
    else if (text[i] === '[' && (depth -= 1) === 0) return text[i - 1] === '!';
  }
  return false;
}
const REFERENCE = /^( {0,3}\[[^\]\n]+\]:[ \t]*)(<[^>\n]*>|\S+)/gm;
const HTML_ATTRIBUTE = /\b(src|href)=(["'])([^"'\n]+)\2/g;
// Looser than the patterns above on purpose: it also sees HTML attributes with spaces around "=" or
// no quotes, which are not rewritten, so a link to a left-out file in such a shape fails the build.
const ANY_TARGET = /(?:\]\(\s*|\]:[ \t]*|\b(?:src|href)[ \t]*=[ \t]*["']?)(<[^>\n]*>|[^\s()"'<>]+)/g;

/**
 * Rewrites relative links to left-out files (leftOutTarget) in one Markdown file to
 * absolute GitHub URLs at `ref`: /raw/ for embedded images, /tree/ for folders, /blob/
 * otherwise. Everything else is returned exactly as written.
 */
export function rewriteLinks(text, file, at) {
  return text
    .replace(INLINE_TARGET, (match, target, title, offset) => {
      const url = leftOutUrl(target, file, at, isImage(text, offset));
      return url ? `](${url}${title})` : match;
    })
    .replace(REFERENCE, (match, lead, target) => {
      const url = leftOutUrl(target, file, at, EMBEDDABLE.test(target.replace(/[?#].*$/, '').replace(/>$/, '')));
      return url ? lead + url : match;
    })
    .replace(HTML_ATTRIBUTE, (match, name, quote, target) => {
      const url = leftOutUrl(target, file, at, name === 'src');
      return url ? `${name}=${quote}${url}${quote}` : match;
    });
}

/** Link targets that still point to left-out files after rewriting (a shape the rewriter does not know). */
function leftoverLinks(text, file, leftOut) {
  return [...text.matchAll(ANY_TARGET)].map((match) => match[1]).filter((target) => leftOutTarget(target, file, leftOut));
}

/** What is in the commit but not in the package: a Map of each such file ("blob") and folder ("tree"). */
function leftOutPaths(tracked, packaged) {
  const folders = (file) => file.split('/').slice(0, -1).map((_, i, parts) => parts.slice(0, i + 1).join('/'));
  const kept = new Set(packaged.flatMap((file) => [file, ...folders(file)]));
  const all = tracked.flatMap((file) => [[file, 'blob'], ...folders(file).map((folder) => [folder, 'tree'])]);
  return new Map(all.filter(([name]) => !kept.has(name)));
}

const MARK_START = '<!-- release-package:start -->';
const MARK_END = '<!-- release-package:end -->';

/** Release notes with one Downloads section: appended the first time, replaced between its markers after that. */
export function upsertDownloads(body, { repo = DEFAULT_REPO, tag, version }) {
  const asset = (file) => `[${file}](https://github.com/${repo}/releases/download/${tag}/${file})`;
  const section = [
    MARK_START,
    '## Downloads',
    '',
    `- ${asset(`${NAME}-${version}.tar.gz`)}: app source, scripts and docs, without tests and screenshots`,
    `- ${asset(`${NAME}-${version}.zip`)}: the same files as a zip`,
    `- ${asset('SHA256SUMS')}: finds a damaged download with \`sha256sum -c SHA256SUMS --ignore-missing\`; verify a download with \`gh attestation verify <file> --repo ${repo} --signer-workflow ${repo}/.github/workflows/release-package.yml\``,
    `- [Documentation at ${tag}](https://github.com/${repo}/tree/${tag}/docs)`,
    `- Container image: \`ghcr.io/${repo}:${version}\``,
    MARK_END,
  ].join('\n');
  const text = body.replace(/\r\n/g, '\n');
  const start = text.indexOf(MARK_START);
  const end = text.indexOf(MARK_END);
  if (start >= 0 && end > start) return text.slice(0, start) + section + text.slice(end + MARK_END.length);
  const notes = text.trimEnd();
  return `${notes}${notes ? '\n\n' : ''}${section}\n`;
}

const field = (block, start, length) => {
  const slice = block.subarray(start, start + length);
  const end = slice.indexOf(0);
  return slice.subarray(0, end < 0 ? length : end).toString('utf8');
};

/** Regular files from a `git archive` tar stream: [{ path, mode, data }]. Folders and pax headers carry no content of their own. */
export function parseTar(tar) {
  const files = [];
  let longPath = null;
  for (let at = 0; at + 512 <= tar.length;) {
    const header = tar.subarray(at, at + 512);
    if (header.every((byte) => byte === 0)) break;
    const size = parseInt(field(header, 124, 12).trim() || '0', 8);
    const type = String.fromCharCode(header[156] || 48);
    const data = tar.subarray(at + 512, at + 512 + size);
    const prefix = field(header, 345, 155);
    const name = longPath ?? (prefix ? `${prefix}/` : '') + field(header, 0, 100);
    at += 512 + Math.ceil(size / 512) * 512;
    if (type === 'x') { // pax header for the next entry: "<length> key=value\n" records
      for (let offset = 0; offset < data.length;) {
        const space = data.indexOf(0x20, offset);
        const length = Number(data.subarray(offset, space).toString());
        const [key, ...value] = data.subarray(space + 1, offset + length - 1).toString('utf8').split('=');
        if (key === 'path') longPath = value.join('=');
        offset += length;
      }
      continue;
    }
    longPath = null;
    if (type === 'g' || type === '5') continue;
    if (type !== '0') throw new Error(`${name}: only regular files can be packaged (tar entry type "${type}"); a symlink or submodule needs its own handling.`);
    files.push({ path: name, mode: parseInt(field(header, 100, 8).trim(), 8) & 0o111 ? 0o755 : 0o644, data });
  }
  return files;
}

function tarHeader(name, mode, size, mtime) {
  let prefix = '';
  let base = name;
  if (Buffer.byteLength(base) > 100) {
    const cut = name.lastIndexOf('/', 155);
    prefix = name.slice(0, cut);
    base = name.slice(cut + 1);
    if (cut < 0 || Buffer.byteLength(base) > 100 || Buffer.byteLength(prefix) > 155) throw new Error(`${name}: path is too long for the package's tar format.`);
  }
  const header = Buffer.alloc(512);
  const octal = (value, length) => value.toString(8).padStart(length - 1, '0') + '\0';
  header.write(base, 0, 100, 'utf8');
  header.write(octal(mode, 8), 100, 'ascii');
  header.write(octal(0, 8), 108, 'ascii');
  header.write(octal(0, 8), 116, 'ascii');
  header.write(octal(size, 12), 124, 'ascii');
  header.write(octal(mtime, 12), 136, 'ascii');
  header.write('        ', 148, 'ascii');
  header.write('0', 156, 'ascii');
  header.write('ustar\0' + '00', 257, 'ascii');
  header.write('root', 265, 'ascii');
  header.write('root', 297, 'ascii');
  header.write(prefix, 345, 155, 'utf8');
  header.write(header.reduce((sum, byte) => sum + byte, 0).toString(8).padStart(6, '0') + '\0 ', 148, 'ascii');
  return header;
}

/** A gzipped ustar archive of `files`, the same bytes for the same input on one platform. */
export function writeTarGz(files, mtime) {
  const parts = [];
  for (const file of files) {
    parts.push(tarHeader(file.path, file.mode, file.data.length, mtime), file.data, Buffer.alloc((512 - (file.data.length % 512)) % 512));
  }
  parts.push(Buffer.alloc(1024));
  return gzipSync(Buffer.concat(parts), { level: 9 });
}

/** A zip of `files` with UTF-8 names and Unix modes, so executable scripts stay executable. */
export function writeZip(files, mtime) {
  const when = new Date(mtime * 1000);
  const year = Math.max(when.getUTCFullYear(), 1980);
  const dosTime = (when.getUTCHours() << 11) | (when.getUTCMinutes() << 5) | (when.getUTCSeconds() >> 1);
  const dosDate = ((year - 1980) << 9) | ((when.getUTCMonth() + 1) << 5) | when.getUTCDate();
  const locals = [];
  const central = [];
  let offset = 0;
  for (const file of files) {
    const name = Buffer.from(file.path, 'utf8');
    const packed = deflateRawSync(file.data, { level: 9 });
    const common = Buffer.alloc(26); // from "version needed" through "extra length": shared by both headers
    common.writeUInt16LE(20, 0);
    common.writeUInt16LE(0x0800, 2); // UTF-8 names
    common.writeUInt16LE(8, 4); // deflate
    common.writeUInt16LE(dosTime, 6);
    common.writeUInt16LE(dosDate, 8);
    common.writeUInt32LE(crc32(file.data), 10);
    common.writeUInt32LE(packed.length, 14);
    common.writeUInt32LE(file.data.length, 18);
    common.writeUInt16LE(name.length, 22);
    const local = Buffer.alloc(4);
    local.writeUInt32LE(0x04034b50);
    locals.push(local, common, name, packed);
    const lead = Buffer.alloc(6);
    lead.writeUInt32LE(0x02014b50);
    lead.writeUInt16LE((3 << 8) | 20, 4); // made on Unix, so the mode below is honoured
    const tail = Buffer.alloc(14);
    tail.writeUInt32LE(((0o100000 | file.mode) << 16) >>> 0, 6);
    tail.writeUInt32LE(offset, 10);
    central.push(lead, common, tail, name);
    offset += 30 + name.length + packed.length;
  }
  const directory = Buffer.concat(central);
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50);
  end.writeUInt16LE(files.length, 8);
  end.writeUInt16LE(files.length, 10);
  end.writeUInt32LE(directory.length, 12);
  end.writeUInt32LE(offset, 16);
  if (files.length > 0xffff || offset > 0xffffffff) throw new Error('The package is too large for a plain zip file.');
  return Buffer.concat([...locals, directory, end]);
}

/**
 * Packages `ref` of the repository at `cwd` into `outDir`. Returns
 * { version, commit, files, unpackedBytes }; throws, writing nothing, when a
 * check fails. The working tree's .gitattributes applies as well as the one in
 * `ref`, so a tag older than the export-ignore rules packages the same way.
 */
export function buildPackage({ cwd = process.cwd(), ref, outDir, repo = DEFAULT_REPO, publishedTags, backfill = false, snapshot = false, maxBytes = MAX_BYTES }) {
  const git = (args, options = {}) => execFileSync('git', args, { cwd, maxBuffer: 1024 * 1024 * 1024, ...options });
  const commit = git(['rev-parse', '--verify', '--quiet', `${ref}^{commit}`], { encoding: 'utf8' }).trim();
  const mtime = Number(git(['log', '-1', '--format=%ct', commit], { encoding: 'utf8' }).trim());
  // autocrlf off: a Windows checkout must archive the same bytes as CI does.
  const files = parseTar(git(['-c', 'core.autocrlf=false', 'archive', '--format=tar', '--worktree-attributes', commit]));
  const text = (file) => files.find((entry) => entry.path === file)?.data.toString('utf8');
  const version = checkVersion({
    ref, versionTxt: text('version.txt'), packageJson: text('package.json'), webPackageJson: text('web/package.json'), publishedTags, backfill, snapshot,
  });

  const odd = files.map((file) => file.path).filter((file) => /[^\x20-\x7e]/.test(file));
  if (odd.length) {
    throw new Error(`${odd.length} file name(s) outside printable ASCII would be packaged: ${odd.slice(0, 20).join(', ')}${odd.length > 20 ? ', ...' : ''}. `
      + 'Some tar programs (the one built into Windows) misread such names from this package; rename the files, or export-ignore them in .gitattributes.');
  }
  const images = files.map((file) => file.path).filter((file) => IMAGE.test(file) && !file.startsWith('web/public/') && !EXTRA_IMAGES.includes(file));
  if (images.length) {
    throw new Error(`${images.length} image file(s) outside web/public would be packaged: ${images.slice(0, 20).join(', ')}${images.length > 20 ? ', ...' : ''}. `
      + 'Add an export-ignore rule for them to .gitattributes, or move the ones the app serves under web/public.');
  }

  // Links name the tag when there is one, so they read as the release; a snapshot has only its commit.
  const tracked = git(['ls-tree', '-r', '-z', '--name-only', commit], { encoding: 'utf8' }).split('\0').filter(Boolean);
  const leftOut = leftOutPaths(tracked, files.map((file) => file.path));
  const at = { repo, ref: STABLE_TAG.test(ref) ? ref : commit, leftOut };
  for (const file of files) {
    if (!/\.md$/i.test(file.path)) continue;
    const before = file.data.toString('utf8');
    const after = rewriteLinks(before, file.path, at);
    const left = leftoverLinks(after, file.path, leftOut);
    if (left.length) throw new Error(`${file.path}: link(s) to files the package leaves out could not be rewritten: ${left.join(', ')}.`);
    if (after !== before) file.data = Buffer.from(after, 'utf8');
  }

  files.sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0));
  const unpackedBytes = files.reduce((sum, file) => sum + file.data.length, 0);
  const packaged = files.map((file) => ({ ...file, path: `${NAME}-${version}/${file.path}` }));
  const outputs = [
    [`${NAME}-${version}.tar.gz`, writeTarGz(packaged, mtime)],
    [`${NAME}-${version}.zip`, writeZip(packaged, mtime)],
  ];
  for (const [what, bytes] of [['unpacked package', unpackedBytes], ...outputs.map(([name, data]) => [name, data.length])]) {
    if (bytes > maxBytes) {
      throw new Error(`The ${what} is ${bytes} bytes, larger than the ${maxBytes}-byte ceiling. `
        + 'Find what grew (a new screenshot or data folder?) and export-ignore it in .gitattributes, or raise MAX_BYTES on purpose.');
    }
  }
  const sums = outputs.map(([name, data]) => `${createHash('sha256').update(data).digest('hex')}  ${name}\n`).join('');
  mkdirSync(outDir, { recursive: true });
  for (const [name, data] of [...outputs, ['SHA256SUMS', sums]]) writeFileSync(path.join(outDir, name), data);
  return { version, commit, unpackedBytes, files: [...outputs.map(([name, data]) => ({ name, bytes: data.length })), { name: 'SHA256SUMS', bytes: Buffer.byteLength(sums) }] };
}

function options(argv, flags) {
  const found = {};
  for (let i = 0; i < argv.length; i += 1) {
    const name = argv[i].replace(/^--/, '');
    if (!argv[i].startsWith('--') || !(name in flags)) throw new Error(`Unknown argument: ${argv[i]}`);
    if (flags[name] === Boolean) found[name] = true;
    else if (i + 1 < argv.length) found[name] = argv[i += 1];
    else throw new Error(`--${name} needs a value.`);
  }
  return found;
}

function main([command, ...argv]) {
  const repo = process.env.GITHUB_REPOSITORY || DEFAULT_REPO;
  if (command === 'build') {
    const opts = options(argv, { ref: String, out: String, published: String, backfill: Boolean, snapshot: Boolean });
    if (!opts.ref || !opts.out) throw new Error('build needs --ref <tag> and --out <directory>.');
    const publishedTags = opts.published ? readFileSync(opts.published, 'utf8').split(/\r?\n/).filter(Boolean) : undefined;
    const result = buildPackage({ ref: opts.ref, outDir: opts.out, repo, publishedTags, backfill: opts.backfill, snapshot: opts.snapshot });
    console.log(`Packaged ${NAME} ${result.version} (${result.commit}), ${result.unpackedBytes} bytes unpacked:`);
    for (const file of result.files) console.log(`  ${file.bytes.toString().padStart(9)}  ${path.join(opts.out, file.name)}`);
    if (process.env.GITHUB_OUTPUT) writeFileSync(process.env.GITHUB_OUTPUT, `version=${result.version}\n`, { flag: 'a' });
  } else if (command === 'downloads') {
    const opts = options(argv, { tag: String });
    if (!STABLE_TAG.test(opts.tag ?? '')) throw new Error('downloads needs --tag vX.Y.Z.');
    process.stdout.write(upsertDownloads(readFileSync(0, 'utf8'), { repo, tag: opts.tag, version: opts.tag.slice(1) }));
  } else {
    throw new Error('Usage: release-package.mjs build --ref <tag> --out <dir> (--published <file> | --backfill | --snapshot)\n       release-package.mjs downloads --tag <tag> < body.md');
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  try {
    main(process.argv.slice(2));
  } catch (error) {
    console.error(`release-package: ${error.message}`);
    process.exit(1);
  }
}
