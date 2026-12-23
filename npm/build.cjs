'use strict';

const { execFileSync } = require('node:child_process');
const fs = require('node:fs');
const path = require('node:path');
const { version } = require('../package.json');

const root = path.resolve(__dirname, '..');
const dest = path.join(root, 'dist', 'native');
fs.rmSync(dest, { recursive: true, force: true });
for (const os of ['darwin', 'linux', 'windows']) {
  for (const arch of ['amd64', 'arm64']) {
    const dir = path.join(dest, `${os}-${arch}`);
    fs.mkdirSync(dir, { recursive: true });
    const executable = path.join(dir, os === 'windows' ? 'ai-hub.exe' : 'ai-hub');
    execFileSync('go', [
      'build', '-trimpath', '-buildvcs=false', '-ldflags', `-s -w -X main.version=${version}`,
      '-o', executable, '.'
    ], {
      cwd: root, stdio: 'inherit',
      env: { ...process.env, GOOS: os, GOARCH: arch, CGO_ENABLED: '0' },
    });
    fs.chmodSync(executable, 0o755);
  }
}
