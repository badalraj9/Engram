'use strict';

const fs = require('node:fs');
const path = require('node:path');
const { spawnSync } = require('node:child_process');
const { resolveBinary } = require('./platforms.cjs');

function enabled(value) { return !!value && !['0', 'false', 'no'].includes(String(value).toLowerCase()); }

// Only static PowerShell is encoded. Paths are passed through the child
// environment and invoked as literal values, never interpolated into code.
const windowCommand = [
  "$taskSetup = 'Set-Location -LiteralPath $env:ENGRAM_SETUP_CWD; & $env:ENGRAM_SETUP_EXE setup'",
  '$taskEncoded = [Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($taskSetup))',
  "Start-Process -FilePath (Join-Path $PSHOME 'powershell.exe') -WindowStyle Normal -WorkingDirectory $env:ENGRAM_SETUP_CWD -ArgumentList @('-NoProfile','-NoExit','-EncodedCommand',$taskEncoded) -ErrorAction Stop",
].join('; ');

function postInstall({ env = process.env, os = process.platform, resolve = resolveBinary, spawn = spawnSync, output = process.stderr } = {}) {
  const note = message => output.write(`Engram: ${message}\n`);
  if (enabled(env.CI) || enabled(env.ENGRAM_SKIP_SETUP)) {
    note('automatic setup skipped; run engram setup when ready.');
    return 0;
  }
  if (os !== 'win32') {
    note('this platform is experimental; run engram setup in your terminal.');
    return 0;
  }
  if (!env.SESSIONNAME || env.SESSIONNAME.toLowerCase() === 'services' || !env.INIT_CWD) {
    note('no interactive desktop/project context was established; run engram setup from your project.');
    return 0;
  }
  try {
    const executable = resolve();
    const cwd = fs.realpathSync(env.INIT_CWD);
    if (!fs.statSync(cwd).isDirectory()) throw new Error('the installation directory is not a directory');
    const systemRoot = env.SystemRoot || env.SYSTEMROOT;
    if (!systemRoot) throw new Error('Windows system directory is unknown');
    const powershell = path.join(systemRoot, 'System32', 'WindowsPowerShell', 'v1.0', 'powershell.exe');
    const result = spawn(powershell, ['-NoProfile', '-NonInteractive', '-EncodedCommand', Buffer.from(windowCommand, 'utf16le').toString('base64')], {
      shell: false, windowsHide: true, encoding: 'utf8',
      env: { ...env, ENGRAM_SETUP_EXE: executable, ENGRAM_SETUP_CWD: cwd },
    });
    if (result.error || result.status !== 0) throw result.error || new Error(String(result.stderr || 'the terminal launcher failed').trim());
    note('opened the setup terminal. Installation and setup completion are separate; resume with engram setup if needed.');
  } catch (error) {
    // A failed desktop launch must not hang or destroy an otherwise usable
    // installation. Disabled install scripts likewise require explicit setup.
    note(`could not open setup: ${error.message}\nRun engram setup in your terminal.`);
  }
  return 0;
}

if (require.main === module) process.exitCode = postInstall();
module.exports = { postInstall, windowCommand };
