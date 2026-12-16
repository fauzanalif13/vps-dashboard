import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import readline from 'node:readline';
import readlinePromises from 'node:readline/promises';
import { color, expandHome, out, warn } from './util.js';
import { SELECTABLE_FEATURES, defaultFeatures, featureLabel, normalizeFeatureList } from './features.js';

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

// Picker checkbox interaktif (panah atas/bawah, spasi, a, Enter). Dipanggil
// sebelum readline dibuat supaya input mentah tidak berebut dengan readline.
function pickFeatures(defaults, { terminalAvailable = true } = {}) {
  const items = SELECTABLE_FEATURES.map((f) => ({
    ...f,
    on: defaults.includes(f.id),
    hint: f.id === 'terminal' && !terminalAvailable ? ' (systemd user tidak tersedia)' : '',
  }));

  return new Promise((resolve) => {
    const input = process.stdin;
    const output = process.stdout;
    let idx = 0;
    let rendered = 0;

    const finish = () => {
      input.removeListener('keypress', onKey);
      try { input.setRawMode(false); } catch { /* ignore */ }
      input.pause();
      output.write('\x1b[?25h');
    };

    const chosen = () => items.filter((it) => it.on).map((it) => it.id);

    const render = (first = false) => {
      if (!first) output.write(`\x1b[${rendered}A\x1b[J`);
      const lines = [
        `${color.cyan('?')} ${color.bold('Pilih komponen yang ingin dipasang')}`,
        color.dim('  ↑/↓ pindah · Spasi centang/lepas · A semua/tidak · Enter lanjut'),
        color.dim('  Ringkasan & Pengaturan selalu aktif; menu yang tidak dicentang tidak tampil di sidebar.'),
        '',
      ];
      items.forEach((it, i) => {
        const cur = i === idx;
        const box = it.on ? color.green('[x]') : color.dim('[ ]');
        const arrow = cur ? color.cyan('❯') : ' ';
        const label = cur ? color.bold(it.label) : it.label;
        lines.push(`  ${arrow} ${box} ${label} ${color.dim(`— ${it.desc}${it.hint}`)}`);
      });
      output.write(`${lines.join('\n')}\n`);
      rendered = lines.length;
    };

    const onKey = (str, key) => {
      if (!key) return;
      if (key.ctrl && key.name === 'c') {
        finish();
        output.write('\n');
        process.exit(130);
      }
      if (key.name === 'up' || key.name === 'k') {
        idx = (idx - 1 + items.length) % items.length;
        render();
      } else if (key.name === 'down' || key.name === 'j') {
        idx = (idx + 1) % items.length;
        render();
      } else if (key.name === 'space') {
        items[idx].on = !items[idx].on;
        render();
      } else if (key.name === 'a') {
        const all = items.every((it) => it.on);
        for (const it of items) it.on = !all;
        render();
      } else if (key.name === 'return' || key.name === 'enter') {
        finish();
        output.write(`\x1b[${rendered}A\x1b[J`);
        const on = chosen();
        const labels = items.filter((it) => it.on).map((it) => it.label);
        output.write(`${color.cyan('?')} Komponen dipilih: ${on.length ? labels.join(', ') : color.dim('hanya Ringkasan & Pengaturan')}\n\n`);
        resolve(normalizeFeatureList(on));
      }
    };

    readline.emitKeypressEvents(input);
    input.setRawMode(true);
    input.resume();
    output.write('\x1b[?25l');
    input.on('keypress', onKey);
    render(true);
  });
}

export async function collectOptions(defaults) {
  const interactive = process.stdin.isTTY && process.stdout.isTTY && !defaults.yes;
  if (!interactive) {
    if (!defaults.yes) warn('Bukan terminal interaktif: memakai pilihan default. Gunakan --yes untuk senyap.');
    return { ...defaults, features: normalizeFeatureList(defaults.features ?? defaultFeatures({ terminalAvailable: defaults.terminalAvailable !== false })) };
  }

  out(color.bold('\nKonfigurasi VPS Dashboard'));
  out(color.dim('Tekan Enter untuk memakai nilai dalam [kurung].\n'));

  const features = await pickFeatures(normalizeFeatureList(defaults.features ?? defaultFeatures()), {
    terminalAvailable: defaults.terminalAvailable !== false,
  });
  const wantTerminal = features.includes('terminal');
  const wantAIRouter = features.includes('airouter');

  const rl = readlinePromises.createInterface({ input: process.stdin, output: process.stdout });
  try {
    const dir = await ask(rl, 'Folder instalasi', defaults.dir);
    const port = await askInt(rl, 'Port dashboard (hanya 127.0.0.1)', defaults.port, 1, 65535);
    const tz = await askText(rl, 'Zona waktu', defaults.tz, (v) => (!v ? 'Wajib diisi' : null));

    const tailscale = await askBool(rl, 'Aktifkan akses lewat Tailscale (forward di antarmuka tailscale0)', defaults.tailscale);
    let tailscaleHttps = false;
    if (tailscale) {
      tailscaleHttps = await askBool(
        rl,
        'Pasang juga container Tailscale untuk HTTPS https://vpsdash.<tailnet>.ts.net (butuh login)',
        defaults.tailscaleHttps,
      );
    }

    let router = false;
    if (wantAIRouter && defaults.routerAvailable) {
      router = await askBool(rl, 'Gabungkan panel ke network ai-router_default (halaman AI Router)', defaults.router);
    } else if (wantAIRouter) {
      out(color.dim('• Network ai-router_default belum ada; integrasi AI Router dilewati (bisa diaktifkan nanti dengan vpsdash router on).'));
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
    out(`  Komponen    ${features.length ? features.map(featureLabel).join(', ') : 'Ringkasan & Pengaturan saja'}`);
    out(`  Terminal    ${wantTerminal ? 'ya' : 'tidak'}`);
    out(`  Tailscale   ${tailscale ? (tailscaleHttps ? 'ya (forward + HTTPS)' : 'ya (forward)') : 'tidak'}`);
    out(`  AI Router   ${wantAIRouter ? (router ? 'ya' : 'tampil, belum gabung network') : 'tidak'}`);
    out(`  Auto-sync   ${sync ? syncRemote : 'tidak'}`);
    const go = await askBool(rl, 'Lanjutkan?', true);
    if (!go) throw new Error('dibatalkan oleh pengguna');

    return {
      ...defaults,
      dir,
      port,
      tz,
      features,
      tailscale,
      tailscaleHttps,
      router,
      sync,
      syncRemote,
      syncKey,
    };
  } finally {
    rl.close();
  }
}
