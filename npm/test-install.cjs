'use strict';

const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const fs = require('node:fs');
const path = require('node:path');
const os = require('node:os');
const pkg = require('../package.json');

const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'ai-hub-npm-'));
try {
  const prefix = path.join(tmp, 'prefix');
  const win = process.platform === 'win32';
  // Yarn sets npm_execpath to Yarn itself. Always pack with npm.
  const useNpm = /npm-cli\.js$/i.test(process.env.npm_execpath || '');
  const runner = useNpm ? process.execPath : win ? 'cmd.exe' : 'npm';
  const prefixArgs = useNpm ? [process.env.npm_execpath] : win ? ['/d', '/c', 'npm.cmd'] : [];
  const npm = (...args) => execFileSync(runner, [
    ...prefixArgs, ...args, '--offline', '--no-audit', '--no-fund'
  ], { stdio: 'inherit' });
  npm('pack', '--pack-destination', tmp);
  const archive = fs.readdirSync(tmp).find(name => name.endsWith('.tgz'));
  assert.equal(archive, `ai-hub-terminal-${pkg.version}.tgz`);
  npm('install', '--global', '--prefix', prefix, '--ignore-scripts', path.join(tmp, archive));

  const bin = win ? prefix : path.join(prefix, 'bin');
  const run = flag => execFileSync(
    win ? 'cmd.exe' : path.join(bin, 'ai-hub'),
    win ? ['/d', '/c', 'ai-hub.cmd', flag] : [flag],
    { cwd: tmp, encoding: 'utf8', env: { ...process.env, PATH: bin + path.delimiter + process.env.PATH } }
  );
  assert.equal(run('--version').trim(), 'ai-hub ' + pkg.version);
  assert.match(run('--help'), /\/history/);
  console.log('Global npm installation passed on', process.platform, process.arch);
} finally {
  fs.rmSync(tmp, { recursive: true, force: true });
}
