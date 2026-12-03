'use strict';

const fs = require('node:fs');
const path = require('node:path');
const { spawnSync } = require('node:child_process');
const { targets, targetOf, nativeName } = require('./platforms.cjs');
const sourceManifest = require('./package.json');
const repository = path.resolve(__dirname, '..', '..');

function within(parent, child) {
  const relative = path.relative(parent, child);
  return relative !== '' && !relative.startsWith(`..${path.sep}`) && relative !== '..' && !path.isAbsolute(relative);
}

function inspectBinary(file, version, target) {
  const result = spawnSync('go', ['version', '-m', file], { encoding: 'utf8', shell: false, windowsHide: true });
  if (result.error || result.status !== 0) throw new Error(`Cannot inspect Go build metadata: ${result.error?.message || result.stderr}`);
  const info = result.stdout;
  const stamp = info.match(/engram\/internal\/version\.Version=([^\s"]+)/)?.[1];
  const setting = key => info.split(/\r?\n/).some(line => line.trim() === `build\t${key}` || line.trim().replace(/\s+/, ' ') === `build ${key}`);
  if (stamp !== version || !/\bpath\s+engram\/cmd\/engram(?:\s|$)/.test(info) ||
      !setting(`GOOS=${target.goos}`) || !setting(`GOARCH=${target.goarch}`) || !setting('CGO_ENABLED=0')) {
    throw new Error(`Native build identity/target differs from ${version} ${target.goos}/${target.goarch}: ${file}`);
  }
}

// Preparation is a release-builder operation, never an install hook. The
// release metadata is the version source; the source package's dev version is
// not independently promoted to a release version.
function prepare(dist, out, { nativeOnly = false, publishable = false } = {}) {
  if (nativeOnly && publishable) throw new Error('A native-only test package cannot be publishable.');
  dist = fs.realpathSync(dist);
  out = path.resolve(out);
  if (out === dist || fs.existsSync(out)) throw new Error('Output must be a new staging directory; existing files are never cleaned automatically.');
  const metadata = JSON.parse(fs.readFileSync(path.join(dist, 'metadata.json'), 'utf8'));
  const version = metadata.version;
  if (typeof version !== 'string' || !/^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/.test(version)) {
    throw new Error('GoReleaser metadata has no supported semantic version.');
  }
  if (metadata.project_name !== 'engram') throw new Error('Release metadata is not for Engram.');
  const artifacts = JSON.parse(fs.readFileSync(path.join(dist, 'artifacts.json'), 'utf8'));
  if (!Array.isArray(artifacts)) throw new Error('Expected GoReleaser artifacts array.');
  const selected = nativeOnly ? [targetOf()] : targets;
  const binaries = selected.map(target => {
    const matches = artifacts.filter(a => a.type === 'Binary' && a.extra?.ID === 'engram' &&
      a.extra?.Binary === 'engram' && a.goos === target.goos && a.goarch === target.goarch &&
      (!a.goamd64 || a.goamd64 === 'v1'));
    if (matches.length !== 1 || matches[0].name !== target.binary) {
      throw new Error(`Expected exactly one baseline Engram binary for ${target.goos}/${target.goarch}.`);
    }
    const file = fs.realpathSync(path.resolve(repository, matches[0].path));
    if (!within(dist, file)) throw new Error(`Artifact escapes the release directory: ${file}`);
    inspectBinary(file, version, target);
    return { target, file };
  });
  // Validate all artifacts before creating any package output.
  fs.mkdirSync(out, { recursive: true });
  const packages = [];
  for (const { target, file } of binaries) {
    const dir = path.join(out, `native-${target.os}-${target.cpu}`);
    fs.mkdirSync(path.join(dir, 'bin'), { recursive: true });
    fs.copyFileSync(file, path.join(dir, 'bin', target.binary));
    fs.chmodSync(path.join(dir, 'bin', target.binary), 0o755);
    const manifest = {
      name: nativeName(target), version, private: !publishable,
      description: `Engram native executable for ${target.os}/${target.cpu}`,
      license: 'Apache-2.0', os: [target.os], cpu: [target.cpu],
      files: ['bin', 'LICENSE', 'NOTICE'], publishConfig: { access: 'public' },
    };
    fs.writeFileSync(path.join(dir, 'package.json'), `${JSON.stringify(manifest, null, 2)}\n`);
    copyLegal(dir);
    packages.push({ name: manifest.name, dir, target });
  }
  const cliDir = path.join(out, 'cli');
  fs.mkdirSync(cliDir);
  for (const file of ['cli.cjs', 'platforms.cjs', 'postinstall.cjs']) fs.copyFileSync(path.join(__dirname, file), path.join(cliDir, file));
  fs.chmodSync(path.join(cliDir, 'cli.cjs'), 0o755);
  const manifest = {
    ...sourceManifest, version, private: !publishable,
    optionalDependencies: Object.fromEntries(binaries.map(({ target }) => [nativeName(target), version])),
    os: [...new Set(binaries.map(({ target }) => target.os))],
    cpu: [...new Set(binaries.map(({ target }) => target.cpu))],
  };
  // The release tarball deliberately excludes the development test script.
  manifest.scripts = { postinstall: sourceManifest.scripts.postinstall };
  fs.writeFileSync(path.join(cliDir, 'package.json'), `${JSON.stringify(manifest, null, 2)}\n`);
  fs.copyFileSync(path.join(repository, 'README.md'), path.join(cliDir, 'README.md'));
  copyLegal(cliDir);
  return { version, private: !publishable, cliDir, packages };
}

function copyLegal(dir) {
  for (const file of ['LICENSE', 'NOTICE']) fs.copyFileSync(path.join(repository, file), path.join(dir, file));
}

if (require.main === module) {
  try {
    const args = process.argv.slice(2);
    const flags = new Set(args.filter(x => x.startsWith('--')));
    if (args.length < 2 || args[0].startsWith('--') || args[1].startsWith('--') ||
        args.slice(2).some(x => !['--native-only', '--publishable'].includes(x))) {
      throw new Error('Usage: node prepare.cjs <goreleaser-dist> <new-staging-dir> [--native-only | --publishable]');
    }
    process.stdout.write(`${JSON.stringify(prepare(args[0], args[1], { nativeOnly: flags.has('--native-only'), publishable: flags.has('--publishable') }), null, 2)}\n`);
  } catch (error) { process.stderr.write(`Engram package preparation: ${error.message}\n`); process.exitCode = 1; }
}

module.exports = { prepare, inspectBinary, within };
