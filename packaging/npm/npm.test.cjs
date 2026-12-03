'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { spawn, spawnSync } = require('node:child_process');
const readline = require('node:readline');
const { targets, targetOf, nativeName, resolveBinary } = require('./platforms.cjs');
const { postInstall, windowCommand } = require('./postinstall.cjs');
const { prepare, inspectBinary, within } = require('./prepare.cjs');
const manifest = require('./package.json');

function temporary(t, beforeRemove) {
  const base = path.resolve(os.tmpdir());
  const dir = fs.mkdtempSync(path.join(base, 'engram-npm-'));
  t.after(async () => {
    if (beforeRemove) await beforeRemove();
    assert.ok(within(base, path.resolve(dir)));
    fs.rmSync(dir, { recursive: true, force: true });
  });
  return dir;
}

test('platform mappings cover the release matrix and reject unsupported targets', () => {
  assert.equal(targets.length, 6);
  for (const target of targets) {
    assert.equal(targetOf(target.os, target.cpu), target);
    assert.equal(manifest.optionalDependencies[nativeName(target)], manifest.version);
  }
  assert.throws(() => targetOf('freebsd', 'x64'), /Unsupported platform/);
  assert.throws(() => targetOf('win32', 'ia32'), /Unsupported platform/);
});

test('native resolution rejects missing or mismatched payloads', t => {
  const dir = temporary(t);
  const target = targetOf();
  const metadata = path.join(dir, 'package.json');
  fs.writeFileSync(metadata, JSON.stringify({ name: nativeName(target), version: '99.0.0' }));
  assert.throws(() => resolveBinary({ resolve: () => metadata }), /name\/version does not match/);
  fs.writeFileSync(metadata, JSON.stringify({ name: nativeName(target), version: manifest.version }));
  assert.throws(() => resolveBinary({ resolve: () => metadata }), /unavailable/);
  assert.throws(() => resolveBinary({ resolve: () => { throw new Error('not installed'); } }), /optional dependencies enabled/);
});

test('postinstall skips CI, explicit opt-out and unestablished desktop context', () => {
  for (const env of [{ CI: 'true' }, { ENGRAM_SKIP_SETUP: '1' }, {}, { SESSIONNAME: 'Services', INIT_CWD: 'x' }]) {
    let touched = false;
    const output = [];
    assert.equal(postInstall({ env, os: 'win32', resolve: () => { touched = true; }, output: { write: x => output.push(x) } }), 0);
    assert.equal(touched, false);
    assert.match(output.join(''), /skipped|no interactive/);
  }
  const output = [];
  postInstall({ env: {}, os: 'linux', output: { write: x => output.push(x) } });
  assert.match(output.join(''), /experimental/);
});

test('Windows launch keeps hostile-looking paths out of executable script text', t => {
  const dir = temporary(t);
  const caller = path.join(dir, "a space & ' quote");
  fs.mkdirSync(caller);
  const executable = path.join(dir, "binary & ' name.exe");
  const messages = [];
  let observed;
  const result = postInstall({
    env: { SESSIONNAME: 'Console', INIT_CWD: caller, SystemRoot: 'C:\\Windows' }, os: 'win32',
    resolve: () => executable,
    spawn: (file, args, options) => { observed = { file, args, options }; return { status: 0 }; },
    output: { write: x => messages.push(x) },
  });
  assert.equal(result, 0);
  assert.equal(observed.options.shell, false);
  assert.equal(observed.options.windowsHide, true);
  assert.equal(observed.options.env.ENGRAM_SETUP_CWD, fs.realpathSync(caller));
  assert.equal(observed.options.env.ENGRAM_SETUP_EXE, executable);
  const code = Buffer.from(observed.args.at(-1), 'base64').toString('utf16le');
  assert.equal(code, windowCommand);
  assert.equal(code.includes(caller), false);
  assert.equal(code.includes(executable), false);
  assert.match(messages.join(''), /opened the setup terminal/);
});

test('terminal failure gives a resumable command without failing installation', t => {
  const dir = temporary(t);
  const output = [];
  postInstall({
    env: { SESSIONNAME: 'Console', INIT_CWD: dir, SystemRoot: 'C:\\Windows' }, os: 'win32',
    resolve: () => path.join(dir, 'engram.exe'), spawn: () => ({ status: 1, stderr: 'launch unavailable' }),
    output: { write: x => output.push(x) },
  });
  assert.match(output.join(''), /could not open setup/);
  assert.match(output.join(''), /Run engram setup/);
});

test('postinstall reports missing native payload without opening a terminal', () => {
  const output = [];
  assert.equal(postInstall({
    env: { SESSIONNAME: 'Console', INIT_CWD: 'unused' }, os: 'win32',
    resolve: () => { throw new Error('native payload is missing'); },
    spawn: () => assert.fail('missing payload must not launch a terminal'),
    output: { write: x => output.push(x) },
  }), 0);
  assert.match(output.join(''), /native payload is missing/);
  assert.match(output.join(''), /Run engram setup/);
});

test('preparation refuses incomplete publishable staging before output', t => {
  const dir = temporary(t);
  const dist = path.join(dir, 'dist');
  fs.mkdirSync(dist);
  fs.writeFileSync(path.join(dist, 'metadata.json'), JSON.stringify({ project_name: 'engram', version: '0.1.0' }));
  fs.writeFileSync(path.join(dist, 'artifacts.json'), '[]');
  const output = path.join(dir, 'packages');
  assert.throws(() => prepare(dist, output, { publishable: true }), /exactly one baseline/);
  assert.equal(fs.existsSync(output), false);
  assert.throws(() => prepare(dist, output, { nativeOnly: true, publishable: true }), /cannot be publishable/);
  fs.writeFileSync(path.join(dist, 'metadata.json'), JSON.stringify({ project_name: 'engram', version: 'not-a-version' }));
  assert.throws(() => prepare(dist, output), /semantic version/);
  assert.equal(fs.existsSync(output), false);
});

const dist = process.env.ENGRAM_NPM_DIST;
const installed = process.env.ENGRAM_NPM_INSTALLED;

test('real GoReleaser payload stages privately and rejects a mismatched stamp', { skip: !dist }, t => {
  const dir = temporary(t);
  const result = prepare(dist, path.join(dir, 'packages'), { nativeOnly: true });
  const target = targetOf();
  assert.equal(result.private, true);
  assert.equal(result.packages.length, 1);
  const packageJSON = JSON.parse(fs.readFileSync(path.join(result.cliDir, 'package.json'), 'utf8'));
  assert.equal(packageJSON.private, true);
  assert.equal(packageJSON.optionalDependencies[nativeName(target)], result.version);
  const binary = path.join(result.packages[0].dir, 'bin', target.binary);
  assert.throws(() => inspectBinary(binary, '99.99.99', target), /identity\/target differs/);
  assert.throws(() => prepare(dist, result.cliDir, { nativeOnly: true }), /new staging directory/);
});

function cleanEnv(root) {
  const env = Object.fromEntries(Object.entries(process.env).filter(([key]) => !key.toUpperCase().startsWith('ENGRAM_')));
  return {
    ...env, CI: 'true', HOME: root, USERPROFILE: root,
    APPDATA: path.join(root, 'c'), XDG_CONFIG_HOME: path.join(root, 'c'), LOCALAPPDATA: path.join(root, 'l'),
  };
}

function installedCLI() {
  return path.join(installed, 'node_modules', ...manifest.name.split('/'), 'cli.cjs');
}

test('locally installed package forwards help, JSON version and exit codes', { skip: !installed }, t => {
  const root = temporary(t);
  fs.mkdirSync(path.join(root, '.git'));
  const env = cleanEnv(root);
  const result = spawnSync(process.execPath, [installedCLI(), 'version', '--json'], { cwd: root, env, encoding: 'utf8', shell: false, windowsHide: true });
  assert.equal(result.status, 0, result.stderr);
  const version = JSON.parse(result.stdout);
  assert.equal(version.version, JSON.parse(fs.readFileSync(path.join(path.dirname(installedCLI()), 'package.json'))).version);
  const help = spawnSync(process.execPath, [installedCLI(), '--help'], { cwd: root, env, encoding: 'utf8', shell: false, windowsHide: true });
  assert.equal(help.status, 0, help.stderr);
  assert.match(help.stdout, /--why/);
  const invalid = spawnSync(process.execPath, [installedCLI(), 'recall', 'space & quote', '--budget', '0'], { cwd: root, env, encoding: 'utf8', shell: false, windowsHide: true });
  assert.equal(invalid.status, 2, invalid.stderr);
  assert.equal(invalid.stdout, '');
  const inspect = spawnSync(process.execPath, [installedCLI(), 'setup', '--json'], { cwd: root, env, encoding: 'utf8', shell: false, windowsHide: true });
  assert.equal(inspect.status, 0, inspect.stderr);
  assert.equal(JSON.parse(inspect.stdout).configured, false);
  assert.deepEqual(fs.readdirSync(root), ['.git']);
});

test('installed launcher carries only MCP JSON-RPC and stops after disconnect', { skip: !installed, timeout: 50000 }, async t => {
  // Stop this test's processes before removing the live Badger directory.
  // Test cleanup hooks run in registration order, so keep these as one hook.
  let cleanup;
  const root = temporary(t, async () => { if (cleanup) await cleanup(); });
  fs.mkdirSync(path.join(root, '.git'));
  const data = path.join(root, 'm');
  fs.mkdirSync(data);
  const socket = path.join(data, 'engram.sock');
  const opSocket = path.join(data, 'engram-op.sock');
  const config = path.join(root, 'engram config.toml');
  fs.writeFileSync(config, `data_dir = ${JSON.stringify(data.replaceAll('\\', '/'))}\nuds_path = ${JSON.stringify(socket.replaceAll('\\', '/'))}\nop_uds_path = ${JSON.stringify(opSocket.replaceAll('\\', '/'))}\n`);
  const env = cleanEnv(root);
  const child = spawn(process.execPath, [installedCLI(), 'mcp', '--config', config], { cwd: root, env, stdio: ['pipe', 'pipe', 'pipe'], shell: false, windowsHide: true });
  let errors = '';
  child.stderr.on('data', b => { errors += b.toString(); });
  const lines = readline.createInterface({ input: child.stdout });
  const responses = [];
  let pending;
  let holderPID;
  const exited = new Promise((resolve, reject) => {
    child.once('error', reject);
    child.once('close', code => resolve(code));
  });
  lines.on('line', line => {
    try {
      const response = JSON.parse(line);
      assert.equal(response.jsonrpc, '2.0');
      responses.push(response);
      if (pending) { const ready = pending; pending = undefined; ready(); }
    } catch (error) { errors += `\nInvalid stdout: ${line}\n${error.message}`; }
  });
  cleanup = async () => {
    // PID is obtained from this test's own operator socket and checked below.
    // Never target a holder discovered from a developer's ambient config.
    if (child.exitCode === null) {
      child.stdin.end();
      if (holderPID) { try { process.kill(holderPID, 'SIGTERM'); } catch {} }
      child.kill();
    }
    await exited.catch(() => {});
    lines.close();
  };
  async function next(id) {
    const deadline = Date.now() + 10000;
    while (!responses.some(r => r.id === id)) {
      if (Date.now() > deadline) throw new Error(`No MCP response ${id}: ${errors}`);
      await Promise.race([new Promise(resolve => { pending = resolve; }), new Promise(resolve => setTimeout(resolve, 100))]);
    }
    return responses.find(r => r.id === id);
  }
  const send = value => child.stdin.write(`${JSON.stringify(value)}\n`);
  send({ jsonrpc: '2.0', id: 1, method: 'initialize', params: { protocolVersion: '2025-06-18', capabilities: {}, clientInfo: { name: 'npm-test', version: '1' } } });
  assert.ok((await next(1)).result);
  const status = spawnSync(process.execPath, [installedCLI(), 'status', '--json', '--config', config], { cwd: root, env, encoding: 'utf8', shell: false, windowsHide: true });
  assert.equal(status.status, 0, status.stderr);
  const holder = JSON.parse(status.stdout).holder;
  assert.equal(path.resolve(holder.socket), path.resolve(socket));
  holderPID = holder.pid;
  send({ jsonrpc: '2.0', method: 'notifications/initialized' });
  send({ jsonrpc: '2.0', id: 2, method: 'tools/call', params: { name: 'remember', arguments: { subject: 'npm-pump', predicate: 'runs', object: 'yes', source: 'npm-test', session: 's1' } } });
  const remember = await next(2);
  assert.equal(remember.result.isError, false);
  assert.match(JSON.stringify(remember.result), /INSERT/);
  send({ jsonrpc: '2.0', id: 3, method: 'tools/call', params: { name: 'recall', arguments: { terms: ['npm-pump'], caller_tier: 'user', budget: 1 } } });
  const recall = await next(3);
  assert.match(JSON.stringify(recall.result), /npm-pump/);
  child.stdin.end();
  assert.equal(await exited, 0, errors);
  assert.equal(responses.length, 3, errors);
  assert.equal(fs.existsSync(socket), false);
  assert.equal(fs.existsSync(opSocket), false);
});
