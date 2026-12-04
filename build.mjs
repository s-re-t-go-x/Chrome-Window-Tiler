import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import zlib from 'node:zlib';

const ROOT_DIR = path.dirname(fileURLToPath(import.meta.url));
const EXT_DIR = path.join(ROOT_DIR, 'extension');
const HUB_DIR = path.join(ROOT_DIR, 'hub');
const DIST_DIR = path.join(ROOT_DIR, 'dist');
const TESTS_DIR = path.join(ROOT_DIR, 'tests');

const SKIP_FILES = new Set(['.DS_Store', 'Thumbs.db']);

function parseArgs(argv) {
  let skipTests = false;
  let genIcons = false;
  let arch = 'amd64';

  for (const arg of argv) {
    if (arg === '--skip-tests') {
      skipTests = true;
    } else if (arg === '--gen-icons') {
      genIcons = true;
    } else if (arg.startsWith('--arch=')) {
      arch = arg.slice('--arch='.length).trim();
    } else if (arg === '-h' || arg === '--help') {
      console.log('Usage: node build.mjs [--skip-tests] [--gen-icons] [--arch=amd64|arm64]');
      process.exit(0);
    } else {
      throw new Error(`Unknown argument: ${arg}`);
    }
  }

  if (arch !== 'amd64' && arch !== 'arm64') {
    throw new Error(`Unsupported --arch=${arch} (expected amd64 or arm64)`);
  }

  return { skipTests, genIcons, arch };
}

function run(cmd, args, cwd, extraEnv = {}) {
  execFileSync(cmd, args, {
    cwd,
    stdio: 'inherit',
    env: { ...process.env, ...extraEnv }
  });
}

function makeCrc32Table() {
  const table = new Uint32Array(256);
  for (let i = 0; i < 256; i++) {
    let c = i;
    for (let k = 0; k < 8; k++) {
      c = (c & 1) !== 0 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    }
    table[i] = c >>> 0;
  }
  return table;
}

const CRC_TABLE = makeCrc32Table();

function crc32(buf) {
  let c = 0xffffffff;
  for (let i = 0; i < buf.length; i++) {
    c = CRC_TABLE[(c ^ buf[i]) & 0xff] ^ (c >>> 8);
  }
  return (c ^ 0xffffffff) >>> 0;
}

function toDosDateTime(date) {
  const year = Math.max(1980, date.getFullYear());
  const dosTime =
    ((date.getHours() & 0x1f) << 11) |
    ((date.getMinutes() & 0x3f) << 5) |
    ((date.getSeconds() >> 1) & 0x1f);
  const dosDate =
    (((year - 1980) & 0x7f) << 9) |
    (((date.getMonth() + 1) & 0x0f) << 5) |
    (date.getDate() & 0x1f);
  return { dosTime, dosDate };
}

function collectExtensionFiles(dir, prefix = '') {
  const entries = fs.readdirSync(dir, { withFileTypes: true });
  entries.sort((a, b) => a.name.localeCompare(b.name));

  const out = [];
  for (const entry of entries) {
    if (SKIP_FILES.has(entry.name) || entry.name.startsWith('.')) {
      continue;
    }
    const absPath = path.join(dir, entry.name);
    const relPosix = prefix ? `${prefix}/${entry.name}` : entry.name;
    if (entry.isDirectory()) {
      out.push(...collectExtensionFiles(absPath, relPosix));
    } else if (entry.isFile()) {
      out.push({ absPath, relPosix });
    }
  }
  return out;
}

function buildZipBuffer(files) {
  const localChunks = [];
  const centralChunks = [];
  let offset = 0;

  for (const file of files) {
    const raw = fs.readFileSync(file.absPath);
    const stat = fs.statSync(file.absPath);
    const { dosTime, dosDate } = toDosDateTime(stat.mtime);
    const nameBuf = Buffer.from(file.relPosix, 'utf8');
    const crc = crc32(raw);

    const deflated = zlib.deflateRawSync(raw, { level: 9 });
    const useDeflate = deflated.length < raw.length;
    const payload = useDeflate ? deflated : raw;
    const method = useDeflate ? 8 : 0;

    // Local file header (30 bytes + name)
    const lfh = Buffer.alloc(30);
    lfh.writeUInt32LE(0x04034b50, 0);
    lfh.writeUInt16LE(20, 4); // PKZIP 2.0
    lfh.writeUInt16LE(0x0800, 6); // UTF-8 filename flag
    lfh.writeUInt16LE(method, 8);
    lfh.writeUInt16LE(dosTime, 10);
    lfh.writeUInt16LE(dosDate, 12);
    lfh.writeUInt32LE(crc, 14);
    lfh.writeUInt32LE(payload.length, 18);
    lfh.writeUInt32LE(raw.length, 22);
    lfh.writeUInt16LE(nameBuf.length, 26);
    lfh.writeUInt16LE(0, 28);

    localChunks.push(lfh, nameBuf, payload);

    // Central directory header (46 bytes + name)
    const cdh = Buffer.alloc(46);
    cdh.writeUInt32LE(0x02014b50, 0);
    cdh.writeUInt16LE(20, 4); // version made by
    cdh.writeUInt16LE(20, 6); // version needed
    cdh.writeUInt16LE(0x0800, 8); // UTF-8 filename flag
    cdh.writeUInt16LE(method, 10);
    cdh.writeUInt16LE(dosTime, 12);
    cdh.writeUInt16LE(dosDate, 14);
    cdh.writeUInt32LE(crc, 16);
    cdh.writeUInt32LE(payload.length, 20);
    cdh.writeUInt32LE(raw.length, 24);
    cdh.writeUInt16LE(nameBuf.length, 28);
    cdh.writeUInt16LE(0, 30);
    cdh.writeUInt16LE(0, 32);
    cdh.writeUInt16LE(0, 34);
    cdh.writeUInt16LE(0, 36);
    cdh.writeUInt32LE(0, 38);
    cdh.writeUInt32LE(offset, 42);

    centralChunks.push(cdh, nameBuf);
    offset += lfh.length + nameBuf.length + payload.length;
  }

  const centralDir = Buffer.concat(centralChunks);
  const eocd = Buffer.alloc(22);
  eocd.writeUInt32LE(0x06054b50, 0);
  eocd.writeUInt16LE(0, 4);
  eocd.writeUInt16LE(0, 6);
  eocd.writeUInt16LE(files.length, 8);
  eocd.writeUInt16LE(files.length, 10);
  eocd.writeUInt32LE(centralDir.length, 12);
  eocd.writeUInt32LE(offset, 16);
  eocd.writeUInt16LE(0, 20);

  return Buffer.concat([...localChunks, centralDir, eocd]);
}

function sha256File(filePath) {
  const hash = createHash('sha256');
  hash.update(fs.readFileSync(filePath));
  return hash.digest('hex');
}

function formatSize(bytes) {
  if (bytes >= 1024 * 1024) {
    return `${(bytes / (1024 * 1024)).toFixed(2)} MB (${bytes} B)`;
  }
  return `${(bytes / 1024).toFixed(2)} KB (${bytes} B)`;
}

function main() {
  const { skipTests, genIcons, arch } = parseArgs(process.argv.slice(2));

  console.log('[1/5] Syncing shared url-batch.js -> hub/frontend/url-batch.js ...');
  fs.copyFileSync(
    path.join(EXT_DIR, 'core', 'url-batch.js'),
    path.join(HUB_DIR, 'frontend', 'url-batch.js')
  );

  const appIconPath = path.join(HUB_DIR, 'assets', 'app-icon.png');
  const sysoPath = path.join(HUB_DIR, `rsrc_windows_${arch}.syso`);
  if (genIcons || !fs.existsSync(appIconPath) || !fs.existsSync(sysoPath)) {
    console.log('[2/5] Generating unified PNG icons & Windows .syso resources ...');
    run('go', ['generate', '.'], HUB_DIR);
  } else {
    console.log('[2/5] Icon & .syso resources up-to-date (pass --gen-icons to regenerate).');
  }

  if (!skipTests) {
    console.log('[3/5] Running Node & Go test suites ...');
    const testFiles = fs
      .readdirSync(TESTS_DIR)
      .filter((f) => f.endsWith('.test.mjs'))
      .sort()
      .map((f) => path.join('tests', f));
    run(process.execPath, ['--test', ...testFiles], ROOT_DIR);
    run('go', ['vet', './...'], HUB_DIR);
    run('go', ['test', '-count=1', './...'], HUB_DIR);
  } else {
    console.log('[3/5] Skipping tests (--skip-tests).');
  }

  fs.mkdirSync(DIST_DIR, { recursive: true });

  const outExe = path.join(DIST_DIR, 'tiler-hub.exe');
  console.log(`[4/5] Building Hub executable (windows/${arch}) -> dist/tiler-hub.exe ...`);
  run(
    'go',
    ['build', '-trimpath', '-ldflags', '-H windowsgui -s -w', '-o', outExe, '.'],
    HUB_DIR,
    {
      CGO_ENABLED: '0',
      GOOS: 'windows',
      GOARCH: arch
    }
  );

  const outZip = path.join(DIST_DIR, 'chrome-window-tiler-extension.zip');
  console.log('[5/5] Packaging Chrome extension -> dist/chrome-window-tiler-extension.zip ...');
  const extFiles = collectExtensionFiles(EXT_DIR);
  if (!extFiles.some((f) => f.relPosix === 'manifest.json')) {
    throw new Error('extension/manifest.json not found');
  }
  const zipBuf = buildZipBuffer(extFiles);
  fs.writeFileSync(outZip, zipBuf);

  console.log('\n=== Build & Package Complete ===');
  for (const item of [
    { label: 'Hub EXE', file: outExe, extra: `windows/${arch}` },
    { label: 'Ext ZIP', file: outZip, extra: `${extFiles.length} files` }
  ]) {
    const size = fs.statSync(item.file).size;
    console.log(`${item.label}: ${path.relative(ROOT_DIR, item.file)} | ${formatSize(size)} | ${item.extra}`);
    console.log(`  SHA-256: ${sha256File(item.file)}`);
  }
}

main();
