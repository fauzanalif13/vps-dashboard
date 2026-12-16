import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';

import { parseArgs } from '../lib/cli.js';
import { readEnv, setEnvKey } from '../lib/envfile.js';
import { copyTemplate } from '../lib/template.js';
import { defaultFeatures, formatFeatureList, normalizeFeatureList } from '../lib/features.js';
import { PKG_ROOT } from '../lib/paths.js';

test('parseArgs membaca opsi dan posisi', () => {
  const { opts, positional } = parseArgs(['setup', '--yes', '--port=3000', '--no-tailscale', '--dir', '/tmp/x']);
  assert.deepEqual(positional, ['setup']);
  assert.equal(opts.yes, true);
  assert.equal(opts.port, '3000');
  assert.equal(opts.tailscale, false);
  assert.equal(opts.dir, '/tmp/x');
});

test('parseArgs mendukung boolean panjang dan subperintah', () => {
  const { opts, positional } = parseArgs(['update', '--check', '--tailscale-https', '-y']);
  assert.deepEqual(positional, ['update']);
  assert.equal(opts.check, true);
  assert.equal(opts.tailscaleHttps, true);
  assert.equal(opts.yes, true);
});

test('parseArgs menolak opsi tak dikenal', () => {
  assert.throws(() => parseArgs(['setup', '--apa-ini']), /tidak dikenal/);
});

test('parseArgs membaca pilihan komponen', () => {
  const { opts } = parseArgs(['setup', '--features', 'docker,files,terminal', '--no-notify', '--minimal']);
  assert.equal(opts.features, 'docker,files,terminal');
  assert.equal(opts.notify, false);
  assert.equal(opts.minimal, true);
  const { opts: o2 } = parseArgs(['setup', '--no-airouter', '--terminal']);
  assert.equal(o2.airouter, false);
  assert.equal(o2.terminal, true);
});

test('daftar komponen dinormalisasi dan ditulis ke .env', () => {
  assert.deepEqual(normalizeFeatureList('terminal, Docker, files'), ['docker', 'files', 'terminal']);
  assert.deepEqual(normalizeFeatureList('core'), []);
  assert.deepEqual(normalizeFeatureList([]), []);
  assert.equal(formatFeatureList([]), 'core');
  assert.equal(formatFeatureList(['notify', 'files']), 'notify,files');
  assert.ok(defaultFeatures().includes('docker'));
  assert.ok(!defaultFeatures({ terminalAvailable: false }).includes('terminal'));
});

test('setEnvKey menjaga komentar, mengganti, dan menghapus', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'vpsdash-env-'));
  try {
    fs.writeFileSync(path.join(dir, '.env'), '# komentar\nVD_PORT=24817\nVD_TZ=UTC\n');
    setEnvKey(dir, 'VD_PORT', '3000');
    setEnvKey(dir, 'COMPOSE_PROFILES', 'tailscale,sync');
    let env = readEnv(dir);
    assert.equal(env.VD_PORT, '3000');
    assert.equal(env.VD_TZ, 'UTC');
    assert.equal(env.COMPOSE_PROFILES, 'tailscale,sync');
    setEnvKey(dir, 'VD_TZ', null);
    env = readEnv(dir);
    assert.equal(env.VD_TZ, undefined);
    assert.match(fs.readFileSync(path.join(dir, '.env'), 'utf8'), /# komentar/);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('copyTemplate bekerja saat paket berada di dalam node_modules', () => {
  const base = fs.mkdtempSync(path.join(os.tmpdir(), 'vpsdash-nm-'));
  try {
    const nm = path.join(base, 'node_modules', 'vpsdash');
    fs.mkdirSync(path.dirname(nm), { recursive: true });
    fs.symlinkSync(PKG_ROOT, nm, 'dir');
    const dest = path.join(base, 'install');
    copyTemplate(nm, dest);
    assert.ok(fs.existsSync(path.join(dest, 'internal/agent/config.go')), 'template harus tersalin');
    assert.ok(fs.existsSync(path.join(dest, 'docker-compose.yml')));
  } finally {
    fs.rmSync(base, { recursive: true, force: true });
  }
});

test('copyTemplate menyalin file runtime, bukan CLI, dan tidak menimpa .env', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'vpsdash-copy-'));
  try {
    fs.writeFileSync(path.join(dir, '.env'), 'VD_PORT=9999\n');
    copyTemplate(PKG_ROOT, dir);
    for (const f of ['Dockerfile', 'docker-compose.yml', '.dockerignore', '.gitignore', 'go.mod', 'main.go', 'internal/agent/config.go', 'deploy/term/install.sh', 'deploy/router/docker-compose.router.yml', '.env.example', 'README.md', 'LICENSE']) {
      assert.ok(fs.existsSync(path.join(dir, f)), `hilang: ${f}`);
    }
    assert.equal(fs.readFileSync(path.join(dir, '.env'), 'utf8'), 'VD_PORT=9999\n');
    assert.ok(!fs.existsSync(path.join(dir, 'bin')), 'bin tidak boleh ikut');
    assert.ok(!fs.existsSync(path.join(dir, 'lib')), 'lib tidak boleh ikut');
    assert.ok(!fs.existsSync(path.join(dir, 'package.json')), 'package.json tidak boleh ikut');
    if (process.platform !== 'win32') {
      assert.ok(fs.statSync(path.join(dir, 'deploy/term/install.sh')).mode & 0o100, 'install.sh harus executable');
    }
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});
