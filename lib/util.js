import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

const tty = process.stdout.isTTY && !process.env.NO_COLOR;
const c = (code) => (s) => (tty ? `\x1b[${code}m${s}\x1b[0m` : String(s));

export const color = {
  bold: c('1'),
  dim: c('2'),
  red: c('31'),
  green: c('32'),
  yellow: c('33'),
  blue: c('34'),
  cyan: c('36'),
};

export function out(msg = '') {
  process.stdout.write(`${msg}\n`);
}

export function note(msg) {
  out(`${color.cyan('•')} ${msg}`);
}

export function ok(msg) {
  out(`${color.green('✔')} ${msg}`);
}

export function warn(msg) {
  process.stderr.write(`${color.yellow('!')} ${msg}\n`);
}

export function die(msg) {
  throw new Error(msg);
}

export function expandHome(p) {
  if (!p) return p;
  if (p === '~') return os.homedir();
  if (p.startsWith('~/')) return path.join(os.homedir(), p.slice(2));
  return p;
}

export function defaultInstallDir() {
  return path.join(os.homedir(), 'vps-dashboard');
}

export function resolveDir(dir) {
  if (dir) return path.resolve(expandHome(dir));
  return findInstallDir() || defaultInstallDir();
}

// Walk up from the current directory looking for an install, then fall back to
// ~/vps-dashboard. Lets users run `vpsdash update` from inside the folder.
export function findInstallDir() {
  let cur = process.cwd();
  for (;;) {
    if (fs.existsSync(path.join(cur, 'docker-compose.yml')) && fs.existsSync(path.join(cur, '.env'))) {
      return cur;
    }
    const parent = path.dirname(cur);
    if (parent === cur) return null;
    cur = parent;
  }
}

export function which(name) {
  const r = spawnSync('sh', ['-c', `command -v ${name}`], { encoding: 'utf8' });
  return r.status === 0 ? r.stdout.trim().split('\n')[0] : null;
}

export function capture(cmd, args = [], { cwd, env, timeout = 30000 } = {}) {
  const r = spawnSync(cmd, args, {
    cwd,
    env: { ...process.env, ...env },
    encoding: 'utf8',
    timeout,
  });
  return {
    ok: r.status === 0,
    status: r.status,
    out: (r.stdout || '').trim(),
    err: (r.stderr || '').trim(),
    error: r.error,
  };
}

export function run(cmd, args = [], { cwd, env, dryRun = false, quiet = false } = {}) {
  const line = [cmd, ...args].join(' ');
  if (dryRun) {
    out(`${color.dim('$')} ${line}`);
    return;
  }
  if (!quiet) out(`${color.dim('$')} ${line}`);
  const r = spawnSync(cmd, args, {
    cwd,
    env: { ...process.env, ...env },
    stdio: 'inherit',
  });
  if (r.error) throw new Error(`${cmd}: ${r.error.message}`);
  if (r.status !== 0) throw new Error(`perintah gagal (exit ${r.status}): ${line}`);
}

export function need(name, hint) {
  if (!which(name)) die(`${name} tidak ditemukan.${hint ? ` ${hint}` : ''}`);
}

export function dockerCompose(dir, args, opts = {}) {
  return run('docker', ['compose', ...args], { cwd: dir, ...opts });
}

export function detectTimezone() {
  try {
    const tz = fs.readFileSync('/etc/timezone', 'utf8').trim();
    if (tz) return tz;
  } catch {
    // ignore
  }
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
  } catch {
    return 'UTC';
  }
}

export function dockerSocketGid() {
  for (const p of ['/var/run/docker.sock', '/run/docker.sock']) {
    try {
      return fs.statSync(p).gid;
    } catch {
      // ignore
    }
  }
  return null;
}

export function hasTailscale() {
  try {
    if (fs.existsSync('/sys/class/net/tailscale0')) return true;
  } catch {
    // ignore
  }
  const r = capture('tailscale', ['status']);
  return r.ok;
}

// The name the browser will use when it opens http://<host>:PORT through the
// Tailscale forward. MagicDNS uses Self.DNSName; fall back to the machine's
// hostname when the CLI is not installed.
export function tailscaleNames() {
  const names = new Set();
  const r = capture('tailscale', ['status', '--json']);
  if (r.ok) {
    try {
      const d = JSON.parse(r.out);
      const dns = String(d.Self?.DNSName || '').replace(/\.$/, '');
      if (dns) {
        names.add(dns);
        names.add(dns.split('.')[0]);
      }
    } catch {
      // ignore
    }
  }
  if (names.size === 0) {
    const h = os.hostname();
    if (h) names.add(h);
  }
  return [...names];
}

export function hasSystemdUser() {
  const r = capture('systemctl', ['--user', 'show-environment']);
  return r.ok;
}

export function hasRouterNetwork(network = 'ai-router_default') {
  const r = capture('docker', ['network', 'inspect', network]);
  return r.ok;
}

export function fmtDate(d) {
  if (!d) return '–';
  const x = d instanceof Date ? d : new Date(d);
  if (Number.isNaN(x.getTime())) return String(d);
  return x.toLocaleString('id-ID', { dateStyle: 'medium', timeStyle: 'short' });
}

export function firstLine(s, n = 100) {
  const line = String(s || '').split('\n')[0].trim();
  return line.length > n ? `${line.slice(0, n - 1)}…` : line;
}

export function readJson(file, fallback = null) {
  try {
    return JSON.parse(fs.readFileSync(file, 'utf8'));
  } catch {
    return fallback;
  }
}
