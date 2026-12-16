import fs from 'node:fs';
import path from 'node:path';
import {
  composeAction,
  help,
  installTerminal,
  logs,
  routerToggle,
  setup,
  status,
  termLogs,
  termStatus,
  token,
  update,
} from './installer.js';
import { color, findInstallDir, ok, out, warn } from './util.js';
import { PKG_ROOT } from './paths.js';
import { SELECTABLE_FEATURES } from './features.js';
import { welcome } from './brand.js';

const VALUE_OPTS = new Set(['dir', 'port', 'tz', 'syncRemote', 'syncKey', 'protected', 'homeDir', 'routerNetwork', 'features']);
const BOOL_OPTS = new Set([
  'yes',
  'force',
  'forceEnv',
  'dryRun',
  'check',
  'tailscale',
  'tailscaleHttps',
  'terminal',
  'router',
  'minimal',
  ...SELECTABLE_FEATURES.map((f) => f.id),
]);

function camel(s) {
  return s.replace(/-([a-z])/g, (_, c) => c.toUpperCase());
}

export function parseArgs(argv) {
  const opts = {};
  const positional = [];
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg === '--') {
      positional.push(...argv.slice(i + 1));
      break;
    }
    if (arg === '-h' || arg === '--help') {
      opts.help = true;
      continue;
    }
    if (arg === '-y') {
      opts.yes = true;
      continue;
    }
    if (arg === '-v' || arg === '--version') {
      opts.version = true;
      continue;
    }
    if (!arg.startsWith('-')) {
      positional.push(arg);
      continue;
    }
    if (!arg.startsWith('--')) throw new Error(`opsi tidak dikenal: ${arg}`);

    let body = arg.slice(2);
    let value;
    const eq = body.indexOf('=');
    if (eq >= 0) {
      value = body.slice(eq + 1);
      body = body.slice(0, eq);
    }

    const negated = body.startsWith('no-');
    if (negated) body = body.slice(3);
    if (negated && body === 'term') {
      opts.noTerm = true;
      continue;
    }
    const key = camel(body);

    if (negated) {
      if (!BOOL_OPTS.has(key)) throw new Error(`opsi tidak dikenal: --no-${body}`);
      opts[key] = false;
      continue;
    }

    if (BOOL_OPTS.has(key)) {
      if (value !== undefined) opts[key] = !['0', 'false', 'no', 'tidak'].includes(value.toLowerCase());
      else opts[key] = true;
      continue;
    }
    if (VALUE_OPTS.has(key)) {
      if (value === undefined) {
        value = argv[++i];
        if (value === undefined || value.startsWith('--')) throw new Error(`opsi --${body} butuh nilai`);
      }
      opts[key] = value;
      continue;
    }
    throw new Error(`opsi tidak dikenal: --${body}`);
  }
  return { opts, positional };
}

function version() {
  try {
    return JSON.parse(fs.readFileSync(path.join(PKG_ROOT, 'package.json'), 'utf8')).version || '0.0.0';
  } catch {
    return '0.0.0';
  }
}

export async function main(argv) {
  const { opts, positional } = parseArgs(argv);
  const command = positional[0];

  if (opts.version || command === 'version') {
    out(version());
    return;
  }
  if (opts.help || command === 'help') {
    help();
    return;
  }
  if (!command) {
    // Dijalankan tanpa argumen (mis. setelah `npm install -g` atau lewat npx):
    // langsung tawarkan pemasangan bila belum ada instalasi.
    const existing = Object.keys(opts).length === 0 ? findInstallDir() : null;
    if (existing) {
      welcome(version());
      ok(`Instalasi VPS Dashboard sudah ada di ${existing}`);
      out(`  ${color.cyan('vpsdash status')}   lihat status container`);
      out(`  ${color.cyan('vpsdash update')}   perbarui dari GitHub`);
      out(`  ${color.cyan('vpsdash help')}     semua perintah`);
      out('');
      return;
    }
    await setup(opts);
    return;
  }

  switch (command) {
    case 'setup':
    case 'install':
      await setup(opts);
      break;
    case 'update':
      await update(opts);
      break;
    case 'status':
      status(opts);
      break;
    case 'token':
      token(opts);
      break;
    case 'logs':
      logs(positional[1], opts);
      break;
    case 'up':
    case 'down':
    case 'restart':
    case 'build':
      composeAction(command, opts);
      break;
    case 'term': {
      const sub = positional[1] || 'status';
      if (sub === 'install') installTerminal(opts);
      else if (sub === 'status') termStatus(opts);
      else if (sub === 'logs') termLogs(opts);
      else throw new Error(`subperintah term tidak dikenal: ${sub} (install|status|logs)`);
      break;
    }
    case 'router': {
      const sub = positional[1] || 'on';
      if (sub === 'on') routerToggle(true, opts);
      else if (sub === 'off') routerToggle(false, opts);
      else throw new Error(`subperintah router tidak dikenal: ${sub} (on|off)`);
      break;
    }
    default:
      warn(`perintah tidak dikenal: ${command}`);
      help();
      process.exitCode = 1;
  }
}
