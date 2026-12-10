import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import readline from 'node:readline/promises';
import { color, expandHome, out, warn } from './util.js';

async function ask(rl, question, def) {
  const suffix = def !== undefined && def !== '' ? ` ${color.dim(`[${def}]`)}` : '';
  const answer = (await rl.question(`${color.cyan('?')} ${question}${suffix}: `)).trim();
  return answer === '' ? def : answer;
}

async function askBool(rl, question, def) {
  const hint = def ? 'Y/n' : 'y/N';
  for (;;) {
    const a = (await ask(rl, `${question} (${hint})`, '')).toLowerCase();
    if (a === '') return def;
    if (['y', 'ya', 'yes', 'true', '1'].includes(a)) return true;
    if (['n', 'no', 'tidak', 'false', '0'].includes(a)) return false;
    warn('Jawab y atau n.');
  }
}

async function askInt(rl, question, def, min, max) {
  for (;;) {
    const a = await ask(rl, question, def);
    const n = Number(a);
    if (Number.isInteger(n) && n >= min && n <= max) return n;
    warn(`Masukkan angka ${min}–${max}.`);
  }
}

async function askText(rl, question, def, validate) {
  for (;;) {
    const a = await ask(rl, question, def);
    if (!validate) return a;
    const err = validate(a);
    if (!err) return a;
    warn(err);
  }
}

function sshRemote(v) {
  if (!/^(git@|ssh:\/\/)/.test(v || '')) return 'Gunakan remote SSH, mis. git@github.com:user/repo.git';
  return null;
}

function keyDir(v) {
  const p = path.resolve(expandHome(v));
  if (!fs.existsSync(p)) return `Folder tidak ada: ${p}`;
  return null;
}

export async function collectOptions(defaults) {
  const interactive = process.stdin.isTTY && process.stdout.isTTY && !defaults.yes;
  if (!interactive) {
    if (!defaults.yes) warn('Bukan terminal interaktif: memakai pilihan default. Gunakan --yes untuk senyap.');
    return { ...defaults };
  }

  const rl = readline.createInterface({ input: process.stdin, output: process.stdout });
  try {
    out(color.bold('\nKonfigurasi VPS Dashboard'));
    out(color.dim('Tekan Enter untuk memakai nilai dalam [kurung].\n'));

    const dir = await ask(rl, 'Folder instalasi', defaults.dir);
    const port = await askInt(rl, 'Port dashboard (hanya 127.0.0.1)', defaults.port, 1, 65535);
    const tz = await askText(rl, 'Zona waktu', defaults.tz, (v) => (!v ? 'Wajib diisi' : null));

    const tailscale = await askBool(rl, 'Aktifkan akses lewat Tailscale (forward di antarmuka tailscale0)', defaults.tailscale);
    let tailscaleHttps = false;
    if (tailscale) {
      tailscaleHttps = await askBool(
        rl,
        'Pasang juga container Tailscale untuk HTTPS https://nama.tailnet.ts.net (butuh login)',
        defaults.tailscaleHttps,
      );
    }

    const terminal = await askBool(rl, 'Pasang layanan Terminal (systemd user, sebagai user Anda)', defaults.terminal);

    let router = false;
    if (defaults.routerAvailable) {
      router = await askBool(rl, 'Gabungkan panel ke network ai-router_default (halaman AI Router)', defaults.router);
    } else {
      out(color.dim('• Network ai-router_default belum ada; integrasi AI Router dilewati.'));
    }

    let sync = false;
    let syncRemote = defaults.syncRemote || '';
    let syncKey = defaults.syncKey || path.join(os.homedir(), '.ssh');
    if (defaults.gitAvailable) {
      sync = await askBool(rl, 'Aktifkan auto-sync ke repo GitHub Anda sendiri (butuh deploy key)', !!defaults.syncRemote);
      if (sync) {
        syncRemote = await askText(rl, 'Remote SSH repo Anda', syncRemote || '', sshRemote);
        syncKey = await askText(rl, 'Folder berisi deploy key + known_hosts', syncKey, keyDir);
        const kd = path.resolve(expandHome(syncKey));
        if (!fs.existsSync(path.join(kd, 'known_hosts'))) {
          warn(`known_hosts tidak ada di ${kd}; sync akan gagal sampai file itu dibuat (ssh-keyscan github.com).`);
        }
        if (!fs.existsSync(path.join(kd, 'id_ed25519'))) {
          warn(`id_ed25519 tidak ada di ${kd}; pastikan nama key sesuai (bisa diatur VD_SYNC_KEY di .env).`);
        }
      }
    }

    out('');
    out(color.bold('Ringkasan'));
    out(`  Folder      ${dir}`);
    out(`  Port        ${port}`);
    out(`  Zona waktu  ${tz}`);
    out(`  Tailscale   ${tailscale ? (tailscaleHttps ? 'ya (forward + HTTPS)' : 'ya (forward)') : 'tidak'}`);
    out(`  Terminal    ${terminal ? 'ya' : 'tidak'}`);
    out(`  AI Router   ${router ? 'ya' : 'tidak'}`);
    out(`  Auto-sync   ${sync ? syncRemote : 'tidak'}`);
    const go = await askBool(rl, 'Lanjutkan?', true);
    if (!go) throw new Error('dibatalkan oleh pengguna');

    return {
      ...defaults,
      dir,
      port,
      tz,
      tailscale,
      tailscaleHttps,
      terminal,
      router,
      sync,
      syncRemote,
      syncKey,
    };
  } finally {
    rl.close();
  }
}
