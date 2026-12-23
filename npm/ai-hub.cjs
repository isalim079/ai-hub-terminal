#!/usr/bin/env node
'use strict';

const { spawn } = require('node:child_process');
const path = require('node:path');
const fs = require('node:fs');

const platform = { darwin: 'darwin', win32: 'windows', linux: 'linux' }[process.platform];
const arch = { x64: 'amd64', arm64: 'arm64' }[process.arch];
if (!platform || !arch) {
  console.error(`AI Hub does not yet support ${process.platform} on ${process.arch}.`);
  process.exit(1);
}

const file = platform === 'windows' ? 'ai-hub.exe' : 'ai-hub';
const executable = path.join(__dirname, '..', 'dist', 'native', `${platform}-${arch}`, file);
if (!fs.existsSync(executable)) {
  console.error('Missing AI Hub executable. Reinstall from the .tgz archive or run npm pack in the source directory.');
  process.exit(1);
}
const child = spawn(executable, process.argv.slice(2), { stdio: 'inherit' });

// The terminal also delivers Ctrl+C to Go, which can cancel just the active reply.
process.on('SIGINT', () => {});
if (platform !== 'windows') {
  for (const signal of ['SIGHUP', 'SIGTERM']) {
    process.on(signal, () => child.kill(signal));
  }
}
child.once('error', (err) => {
  console.error(`Could not start AI Hub: ${err.message}`);
  process.exitCode = 1;
});
child.once('exit', (code, signal) => {
  process.exitCode = code ?? (signal === 'SIGINT' ? 130 : 1);
});
