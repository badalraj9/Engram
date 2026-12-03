'use strict';

const fs = require('node:fs');
const path = require('node:path');
const manifest = require('./package.json');

// Single mapping shared by the installed launcher and release preparation.
const targets = Object.freeze([
  ['win32', 'x64', 'windows', 'amd64'],
  ['win32', 'arm64', 'windows', 'arm64'],
  ['linux', 'x64', 'linux', 'amd64'],
  ['linux', 'arm64', 'linux', 'arm64'],
  ['darwin', 'x64', 'darwin', 'amd64'],
  ['darwin', 'arm64', 'darwin', 'arm64'],
].map(([os, cpu, goos, goarch]) => Object.freeze({
  os, cpu, goos, goarch, binary: os === 'win32' ? 'engram.exe' : 'engram',
})));

function targetOf(os = process.platform, cpu = process.arch) {
  const target = targets.find(t => t.os === os && t.cpu === cpu);
  if (!target) throw new Error(`Unsupported platform ${os}/${cpu}; use a supported release archive.`);
  return target;
}

function nativeName(target, name = manifest.name) {
  const scope = name.slice(0, name.indexOf('/'));
  if (!scope.startsWith('@')) throw new Error('The native package requires a product scope.');
  return `${scope}/native-${target.os}-${target.cpu}`;
}

function resolveBinary({ os = process.platform, cpu = process.arch, resolve = require.resolve } = {}) {
  const target = targetOf(os, cpu);
  const name = nativeName(target);
  try {
    const metadataPath = resolve(`${name}/package.json`);
    const metadata = JSON.parse(fs.readFileSync(metadataPath, 'utf8'));
    if (metadata.name !== name || metadata.version !== manifest.version) {
      throw new Error('Native package name/version does not match the launcher.');
    }
    const executable = path.join(path.dirname(metadataPath), 'bin', target.binary);
    if (!fs.statSync(executable).isFile()) throw new Error('Native executable is missing.');
    fs.accessSync(executable, os === 'win32' ? fs.constants.F_OK : fs.constants.X_OK);
    return executable;
  } catch (error) {
    throw new Error(`Native payload ${name}@${manifest.version} is unavailable: ${error.message}\nReinstall with optional dependencies enabled, or download an Engram release archive.`);
  }
}

module.exports = { targets, targetOf, nativeName, resolveBinary };
