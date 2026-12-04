import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import zlib from 'node:zlib';

const ROOT_DIR = path.dirname(fileURLToPath(import.meta.url));
const EXT_DIR = path.join(ROOT_DIR, 'extension');
const HUB_DIR = path.join(ROOT_DIR, 'hub');
const DIST_DIR = path.join(ROOT_DIR, 'dist');
const TESTS_DIR = path.join(ROOT_DIR, 'tests');

const SKIP_FILES = new Set(['.DS_Store', 'Thumbs.db']);
const VALID_TARGETS = new Set(['windows-amd64', 'windows-arm64', 'darwin-arm64', 'linux-amd64']);
const ALL_TARGETS = ['windows-amd64', 'darwin-arm64', 'linux-amd64'];
const VERSION_RE = /^[0-9A-Za-z._-]+$/;

function readDefaultVersion() {
  const manifestPath = path.join(EXT_DIR, 'manifest.json');
  const manifest = JSON.parse(fs.readFileSync(manifestPath, 'utf8'));
  const ver = String(manifest.version || '').trim();
  if (!VERSION_RE.test(ver)) {
    throw new Error(`Invalid version in extension/manifest.json: ${ver}`);
  }
  return ver;
}

function defaultHostTarget() {
  if (process.platform === 'darwin') return 'darwin-arm64';
  if (process.platform === 'linux') return 'linux-amd64';
  return 'windows-amd64';
}

function resolveTargets(targetArg, archArg) {
  if (targetArg == null) {
    if (archArg != null) {
      return [`windows-${archArg}`];
    }
    return [defaultHostTarget()];
  }

  const tokens = targetArg
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean);
  if (tokens.length === 0) {
    throw new Error('Empty --target value');
  }
  if (tokens.includes('none')) {
    if (tokens.length > 1) {
      throw new Error('--target=none cannot be combined with other targets');
    }
    return [];
  }

  const resolved = [];
  const seen = new Set();
  for (const token of tokens) {
    const expanded = token === 'all' ? ALL_TARGETS : [token];
    for (const t of expanded) {
      if (!VALID_TARGETS.has(t)) {
        throw new Error(
          `Unsupported target "${t}" (expected windows-amd64, windows-arm64, darwin-arm64, linux-amd64, all, or none)`
        );
      }
      if (!seen.has(t)) {
        seen.add(t);
        resolved.push(t);
      }
    }
  }
  return resolved;
}

function parseArgs(argv) {
  let skipTests = false;
  let genIcons = false;
  let archArg = null;
  let targetArg = null;
  let versionArg = null;

  for (const arg of argv) {
    if (arg === '--skip-tests') {
      skipTests = true;
    } else if (arg === '--gen-icons') {
      genIcons = true;
    } else if (arg.startsWith('--arch=')) {
      archArg = arg.slice('--arch='.length).trim();
    } else if (arg.startsWith('--target=')) {
      targetArg = arg.slice('--target='.length).trim();
    } else if (arg.startsWith('--version=')) {
      versionArg = arg.slice('--version='.length).trim();
    } else if (arg === '-h' || arg === '--help') {
      console.log(
        'Usage: node build.mjs [--skip-tests] [--gen-icons] [--version=<ver>] [--target=<list>] [--arch=amd64|arm64]\n' +
          '  --target: comma-separated list of windows-amd64, windows-arm64, darwin-arm64, linux-amd64, all, none'
      );
      process.exit(0);
    } else {
      throw new Error(`Unknown argument: ${arg}`);
    }
  }

  if (archArg != null && archArg !== 'amd64' && archArg !== 'arm64') {
    throw new Error(`Unsupported --arch=${archArg} (expected amd64 or arm64)`);
  }

  const version = (versionArg != null ? versionArg : readDefaultVersion()).replace(/^v/i, '');
  if (!VERSION_RE.test(version)) {
    throw new Error(`Invalid --version="${version}" (expected [0-9A-Za-z._-]+)`);
  }

  const targets = resolveTargets(targetArg, archArg);
  return { skipTests, genIcons, version, targets };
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
      out.push({ absPath, relPosix, mode: 0o100644 });
    }
  }
  return out;
}

function buildZipBuffer(entries) {
  const localChunks = [];
  const centralChunks = [];
  let offset = 0;
  const fallbackDate = new Date();

  for (const entry of entries) {
    let raw;
    let mtime = entry.mtime || fallbackDate;
    if (entry.data != null) {
      raw = Buffer.isBuffer(entry.data) ? entry.data : Buffer.from(entry.data);
    } else if (entry.absPath) {
      raw = fs.readFileSync(entry.absPath);
      if (!entry.mtime) {
        mtime = fs.statSync(entry.absPath).mtime;
      }
    } else {
      throw new Error(`Zip entry ${entry.relPosix} missing both data and absPath`);
    }

    const { dosTime, dosDate } = toDosDateTime(mtime);
    const nameBuf = Buffer.from(entry.relPosix, 'utf8');
    const crc = crc32(raw);
    const mode = entry.mode ?? 0o100644;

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
    cdh.writeUInt16LE((3 << 8) | 20, 4); // version made by: UNIX (3), PKZIP 2.0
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
    cdh.writeUInt32LE(((mode & 0xffff) << 16) >>> 0, 38); // Unix external file attributes
    cdh.writeUInt32LE(offset, 42);

    centralChunks.push(cdh, nameBuf);
    offset += lfh.length + nameBuf.length + payload.length;
  }

  const centralDir = Buffer.concat(centralChunks);
  const eocd = Buffer.alloc(22);
  eocd.writeUInt32LE(0x06054b50, 0);
  eocd.writeUInt16LE(0, 4);
  eocd.writeUInt16LE(0, 6);
  eocd.writeUInt16LE(entries.length, 8);
  eocd.writeUInt16LE(entries.length, 10);
  eocd.writeUInt32LE(centralDir.length, 12);
  eocd.writeUInt32LE(offset, 16);
  eocd.writeUInt16LE(0, 20);

  return Buffer.concat([...localChunks, centralDir, eocd]);
}

function writeTarOctal(buf, offset, length, value) {
  const digits = length - 1;
  const oct = Math.floor(value).toString(8).padStart(digits, '0').slice(-digits);
  buf.write(`${oct}\0`, offset, length, 'ascii');
}

function buildTarGzBuffer(entries) {
  const chunks = [];
  const fallbackDate = new Date();

  for (const entry of entries) {
    const raw = Buffer.isBuffer(entry.data) ? entry.data : Buffer.from(entry.data);
    const nameBuf = Buffer.from(entry.name, 'utf8');
    if (nameBuf.length > 100) {
      throw new Error(`Tar entry name exceeds 100 bytes: ${entry.name}`);
    }

    const header = Buffer.alloc(512, 0);
    nameBuf.copy(header, 0);
    writeTarOctal(header, 100, 8, (entry.mode ?? 0o644) & 0o7777);
    writeTarOctal(header, 108, 8, 0); // uid
    writeTarOctal(header, 116, 8, 0); // gid
    writeTarOctal(header, 124, 12, raw.length);
    const mtimeSec = Math.floor((entry.mtime || fallbackDate).getTime() / 1000);
    writeTarOctal(header, 136, 12, Math.max(0, mtimeSec));
    header.fill(0x20, 148, 156); // checksum placeholder spaces
    header.write('0', 156, 1, 'ascii'); // regular file
    header.write('ustar\0', 257, 6, 'ascii');
    header.write('00', 263, 2, 'ascii');
    writeTarOctal(header, 329, 8, 0); // devmajor
    writeTarOctal(header, 337, 8, 0); // devminor

    let chksum = 0;
    for (let i = 0; i < 512; i++) {
      chksum += header[i];
    }
    const chksumStr = chksum.toString(8).padStart(6, '0').slice(-6);
    header.write(`${chksumStr}\0 `, 148, 8, 'ascii');

    chunks.push(header, raw);
    const remainder = raw.length % 512;
    if (remainder !== 0) {
      chunks.push(Buffer.alloc(512 - remainder, 0));
    }
  }

  chunks.push(Buffer.alloc(1024, 0)); // EOF 2x512 zero blocks
  return zlib.gzipSync(Buffer.concat(chunks), { level: 9 });
}

function escapeXml(str) {
  return String(str)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&apos;');
}

function buildMacInfoPlist(version) {
  const safeVersion = escapeXml(version);
  return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleDevelopmentRegion</key>
  <string>zh_CN</string>
  <key>CFBundleDisplayName</key>
  <string>Chrome Window Tiler Hub</string>
  <key>CFBundleExecutable</key>
  <string>tiler-hub</string>
  <key>CFBundleIdentifier</key>
  <string>com.chrome-window-tiler.hub</string>
  <key>CFBundleInfoDictionaryVersion</key>
  <string>6.0</string>
  <key>CFBundleName</key>
  <string>TilerHub</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>CFBundleShortVersionString</key>
  <string>${safeVersion}</string>
  <key>CFBundleVersion</key>
  <string>${safeVersion}</string>
  <key>LSMinimumSystemVersion</key>
  <string>13.0</string>
  <key>NSHighResolutionCapable</key>
  <true/>
</dict>
</plist>
`;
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

function buildHubTarget(target, version, stagingDir) {
  const [goos, goarch] = target.split('-');

  if (goos === 'windows') {
    const outExe = path.join(DIST_DIR, `tiler-hub-${version}-windows-${goarch}.exe`);
    console.log(`  Building windows/${goarch} -> ${path.relative(ROOT_DIR, outExe)} ...`);
    run(
      'go',
      ['build', '-trimpath', '-ldflags', '-H windowsgui -s -w', '-o', outExe, '.'],
      HUB_DIR,
      {
        CGO_ENABLED: '0',
        GOOS: 'windows',
        GOARCH: goarch
      }
    );
    return { label: `Hub (windows/${goarch})`, file: outExe, extra: `windows/${goarch}` };
  }

  if (goos === 'darwin') {
    const rawBin = path.join(stagingDir, `tiler-hub-darwin-${goarch}`);
    const outZip = path.join(DIST_DIR, `tiler-hub-${version}-macos-${goarch}.zip`);
    console.log(`  Building darwin/${goarch} (.app bundle) -> ${path.relative(ROOT_DIR, outZip)} ...`);
    run(
      'go',
      ['build', '-trimpath', '-ldflags', '-s -w', '-o', rawBin, '.'],
      HUB_DIR,
      {
        CGO_ENABLED: '0',
        GOOS: 'darwin',
        GOARCH: goarch
      }
    );
    const now = new Date();
    const binData = fs.readFileSync(rawBin);
    const iconPath = path.join(HUB_DIR, 'assets', 'app-icon.png');
    const zipBuf = buildZipBuffer([
      {
        relPosix: 'TilerHub.app/Contents/Info.plist',
        data: Buffer.from(buildMacInfoPlist(version), 'utf8'),
        mtime: now,
        mode: 0o100644
      },
      {
        relPosix: 'TilerHub.app/Contents/MacOS/tiler-hub',
        data: binData,
        mtime: now,
        mode: 0o100755
      },
      {
        relPosix: 'TilerHub.app/Contents/Resources/app-icon.png',
        absPath: iconPath,
        mode: 0o100644
      }
    ]);
    fs.writeFileSync(outZip, zipBuf);
    return { label: `Hub (macOS/${goarch})`, file: outZip, extra: `darwin/${goarch} (.app.zip)` };
  }

  if (goos === 'linux') {
    const rawBin = path.join(stagingDir, `tiler-hub-linux-${goarch}`);
    const outTarGz = path.join(DIST_DIR, `tiler-hub-${version}-linux-${goarch}.tar.gz`);
    console.log(`  Building linux/${goarch} -> ${path.relative(ROOT_DIR, outTarGz)} ...`);
    run(
      'go',
      ['build', '-trimpath', '-ldflags', '-s -w', '-o', rawBin, '.'],
      HUB_DIR,
      {
        CGO_ENABLED: '0',
        GOOS: 'linux',
        GOARCH: goarch
      }
    );
    const binStat = fs.statSync(rawBin);
    const tarGzBuf = buildTarGzBuffer([
      {
        name: 'tiler-hub',
        data: fs.readFileSync(rawBin),
        mode: 0o755,
        mtime: binStat.mtime
      }
    ]);
    fs.writeFileSync(outTarGz, tarGzBuf);
    return { label: `Hub (linux/${goarch})`, file: outTarGz, extra: `linux/${goarch} (.tar.gz)` };
  }

  throw new Error(`Unhandled target: ${target}`);
}

function main() {
  const { skipTests, genIcons, version, targets } = parseArgs(process.argv.slice(2));
  console.log(`Build version: ${version} | Hub targets: ${targets.length ? targets.join(', ') : 'none'}`);

  console.log('[1/5] Syncing shared url-batch.js -> hub/frontend/url-batch.js ...');
  fs.copyFileSync(
    path.join(EXT_DIR, 'core', 'url-batch.js'),
    path.join(HUB_DIR, 'frontend', 'url-batch.js')
  );

  const appIconPath = path.join(HUB_DIR, 'assets', 'app-icon.png');
  const windowsArchs = targets
    .filter((t) => t.startsWith('windows-'))
    .map((t) => t.slice('windows-'.length));
  const missingSyso = windowsArchs.some(
    (arch) => !fs.existsSync(path.join(HUB_DIR, `rsrc_windows_${arch}.syso`))
  );

  if (genIcons || !fs.existsSync(appIconPath) || missingSyso) {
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

  const artifacts = [];
  if (targets.length > 0) {
    console.log(`[4/5] Building Hub targets (${targets.join(', ')}) ...`);
    const stagingDir = fs.mkdtempSync(path.join(os.tmpdir(), 'tiler-hub-build-'));
    try {
      for (const target of targets) {
        artifacts.push(buildHubTarget(target, version, stagingDir));
      }
    } finally {
      fs.rmSync(stagingDir, { recursive: true, force: true });
    }
  } else {
    console.log('[4/5] Skipping Hub build (--target=none).');
  }

  const outZipName = `chrome-window-tiler-ext-${version}.zip`;
  const outZip = path.join(DIST_DIR, outZipName);
  console.log(`[5/5] Packaging Chrome extension -> dist/${outZipName} ...`);
  const extFiles = collectExtensionFiles(EXT_DIR);
  if (!extFiles.some((f) => f.relPosix === 'manifest.json')) {
    throw new Error('extension/manifest.json not found');
  }
  const zipBuf = buildZipBuffer(extFiles);
  fs.writeFileSync(outZip, zipBuf);
  artifacts.push({ label: 'Ext ZIP', file: outZip, extra: `${extFiles.length} files` });

  const checksumLines = [];
  console.log('\n=== Build & Package Complete ===');
  for (const item of artifacts) {
    const size = fs.statSync(item.file).size;
    const digest = sha256File(item.file);
    checksumLines.push(`${digest}  ${path.basename(item.file)}`);
    console.log(`${item.label}: ${path.relative(ROOT_DIR, item.file)} | ${formatSize(size)} | ${item.extra}`);
    console.log(`  SHA-256: ${digest}`);
  }

  const checksumPath = path.join(DIST_DIR, 'SHA256SUMS.txt');
  fs.writeFileSync(checksumPath, checksumLines.join('\n') + '\n', 'utf8');
  console.log(`Checksums: ${path.relative(ROOT_DIR, checksumPath)}`);
}

main();
