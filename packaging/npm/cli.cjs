#!/usr/bin/env node
'use strict';

const { spawn } = require('node:child_process');
const { constants } = require('node:os');
const { resolveBinary } = require('./platforms.cjs');

// Forward the real standard streams. The native MCP server is their sole
// writer; this launcher emits no banners, setup prompts or version substitutes.
function forward(executable, args) {
  return new Promise(resolve => {
    const child = spawn(executable, args, { stdio: 'inherit', shell: false, windowsHide: true });
    let finished = false;
    const handlers = new Map();
    const finish = code => {
      if (finished) return;
      finished = true;
      for (const [signal, handler] of handlers) process.removeListener(signal, handler);
      resolve(code);
    };
    for (const signal of ['SIGINT', 'SIGTERM']) {
      const handler = () => {
        try { child.kill(signal); } catch (error) { process.stderr.write(`engram: ${error.message}\n`); }
      };
      handlers.set(signal, handler);
      process.on(signal, handler);
    }
    child.once('error', error => {
      process.stderr.write(`engram: cannot start native executable: ${error.message}\n`);
      finish(1);
    });
    child.once('exit', (code, signal) => finish(code === null ? 128 + (constants.signals[signal] || 1) : code));
  });
}

async function run(args = process.argv.slice(2)) {
  try { return await forward(resolveBinary(), args); }
  catch (error) { process.stderr.write(`engram: ${error.message}\n`); return 1; }
}

if (require.main === module) run().then(code => { process.exitCode = code; });
module.exports = { forward, run };
