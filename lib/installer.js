import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {
  capture,
  color,
  detectTimezone,
  die,
  dockerCompose,
  dockerSocketGid,
  expandHome,
  firstLine,
  fmtDate,
  hasRouterNetwork,
  hasSystemdUser,
  hasTailscale,
  need,
  note,
  ok,
  out,
  resolveDir,
  run,
  tailscaleNames,
  warn,
  which,
} from './util.js';
import { envValue, readEnv, setEnvKey } from './envfile.js';
import { copyTemplate } from './template.js';
import { collectOptions } from './wizard.js';
import { checkUpdate, downloadTarball, latestCommit, readRelease, writeRelease } from './github.js';
import { PKG_ROOT } from './paths.js';
import { AUTHOR, watermark, welcome } from './brand.js';
import {
  SELECTABLE_FEATURES,
  defaultFeatures,
  featureLabel,
  formatFeatureList,
  normalizeFeatureList,
} from './features.js';

const ROUTER_NETWORK = 'ai-router_default';
const ROUTER_OVERRIDE = 'deploy/router/docker-compose.router.yml';

function pkgVersion() {
  try {
    return JSON.parse(fs.readFileSync(path.join(PKG_ROOT, 'package.json'), 'utf8')).version || '0.0.0';
  } catch {
    return '0.0.0';
  }
}

function preflight({ soft = false } = {}) {
  const fail = (msg) => {
    if (soft) warn(msg);
    else die(msg);
  };
  if (!which('docker')) {
    fail('Docker tidak ditemukan. Pasang Docker Engine + Compose v2 lebih dulu: https://docs.docker.com/engine/install/');
    return false;
  }
  const compose = capture('docker', ['compose', 'version']);
  if (!compose.ok) {
    fail('Docker Compose v2 tidak tersedia. Pasang plugin docker-compose-plugin.');
    return false;
  }
  const info = capture('docker', ['info']);
  if (!info.ok) {
    fail(
      'Tidak bisa mengakses Docker daemon. Jalankan sebagai user yang punya akses ke /var/run/docker.sock ' +
        '(biasanya: sudo usermod -aG docker $USER lalu login ulang).',
    );
    return false;
  }
  return true;
}

function gitIdentity() {
  const name = capture('git', ['config', '--global', 'user.name']).out || 'vpsdash-sync';
  const email = capture('git', ['config', '--global', 'user.email']).out || 'vpsdash-sync@localhost';
  return { name, email };
}

function syncEnv(dir, o) {
  const kd = path.resolve(expandHome(o.syncKey));
  const candidates = ['id_ed25519', 'id_rsa', 'id_ecdsa'];
  const keyFile = candidates.find((f) => fs.existsSync(path.join(kd, f))) || 'id_ed25519';
  const id = gitIdentity();
  return [
    `VD_REPO=${envValue(dir)}`,
    `VD_SYNC_REMOTE=${envValue(o.syncRemote)}`,
    `VD_SYNC_KEYS=${envValue(kd)}`,
    `VD_SYNC_KEY=${envValue(`/keys/${keyFile}`)}`,
    `VD_GIT_NAME=${envValue(id.name)}`,
    `VD_GIT_EMAIL=${envValue(id.email)}`,
  ];
}

function buildEnvText(o, { uid, gid, dockerGid, home }) {
  const profiles = [];
  if (o.tailscale) profiles.push('tailscale');
  if (o.tailscaleHttps) profiles.push('tailscale-https');
  if (o.sync) profiles.push('sync');

  const lines = [
    '# Dibuat oleh `vpsdash setup`. File ini berisi pengaturan lokal dan tidak',
    '# boleh di-commit (sudah ada di .gitignore).',
    `VD_UID=${uid}`,
    `VD_GID=${gid}`,
  ];
  if (dockerGid !== null) lines.push(`DOCKER_GID=${dockerGid}`);
  lines.push(
    `VD_PORT=${o.port}`,
    `VD_TZ=${envValue(o.tz)}`,
    `VD_HOME_DIR=${envValue(o.homeDir)}`,
    `VD_BACKUP_DIR=${envValue(path.join(o.homeDir, 'backups', 'vpsdash'))}`,
    `VD_PROTECTED=${envValue(o.protected || '')}`,
    `VD_TERM_DIR=${envValue(path.join(home, '.local', 'state', 'vpsdash-term'))}`,
    `VD_FEATURES=${envValue(formatFeatureList(o.features || []))}`,
  );
  // The browser reaches the forward on the host's own Tailscale name as well
  // as the optional https://vpsdash.<tailnet>.ts.net container.
  const hosts = ['vpsdash', 'vpsdash.*.ts.net', ...(o.tailscale ? o.tailscaleHosts || [] : [])];
  lines.push(`VD_HOSTS=${envValue([...new Set(hosts)].join(','))}`);
  lines.push(`COMPOSE_PROFILES=${envValue(profiles.join(','))}`);
  if (o.router) {
    lines.push(
      `COMPOSE_FILE=${envValue(`docker-compose.yml:${ROUTER_OVERRIDE}`)}`,
      `VD_ROUTER_NETWORK=${envValue(o.routerNetwork || ROUTER_NETWORK)}`,
    );
  }
  if (o.sync) lines.push(...syncEnv(o.dir, o));
  return lines;
}

function ensureGitRepo(dir, remote) {
  if (!which('git')) die('git tidak ditemukan (dibutuhkan untuk auto-sync).');
  if (!fs.existsSync(path.join(dir, '.git'))) {
    run('git', ['init', '-q', '-b', 'main'], { cwd: dir });
    note('Repo git lokal dibuat di folder instalasi.');
  }
  const cur = capture('git', ['remote', 'get-url', 'origin'], { cwd: dir });
  if (!cur.ok) {
    run('git', ['remote', 'add', 'origin', remote], { cwd: dir });
  } else if (cur.out !== remote) {
    warn(`Remote origin yang ada (${cur.out}) berbeda dari ${remote}; dibiarkan apa adanya.`);
  }
}

async function stampRelease(dir, latest = null) {
  const data = {
    version: pkgVersion(),
    installedAt: new Date().toISOString(),
    commit: latest?.sha || null,
    commitDate: latest?.date || null,
  };
  writeRelease(dir, data);
  return data;
}

function printDone(dir, o, { updated = false } = {}) {
  const env = readEnv(dir);
  const port = env.VD_PORT || String(o.port || 24817);
  const features = o.features ?? normalizeFeatureList(env.VD_FEATURES);
  out('');
  ok(updated ? `Dashboard diperbarui di ${dir}` : `Dashboard terpasang di ${dir}`);
  out(`  ${color.bold(updated ? 'VPS Dashboard siap dipakai kembali.' : 'Selamat datang di VPS Dashboard!')} ${color.dim('Semoga membantu mengelola server Anda.')}`);
  out(`  Komponen: ${features.length ? features.map(featureLabel).join(', ') : 'Ringkasan & Pengaturan saja'}`);
  out(`  ${watermark()}`);
  out('');
  out(color.bold('Langkah berikutnya'));
  out(`  1. Token setup:   ${color.cyan('vpsdash token')}`);
  out(`  2. Akses lokal:   ssh -N -L 8443:127.0.0.1:${port} <user>@<ip-vps>`);
  out(`     lalu buka      http://localhost:8443`);
  if (o.tailscale) {
    out(`  3. Tailscale:     buka http://<nama-tailscale-vps>:${port} dari perangkat di tailnet Anda`);
    if (o.tailscaleHttps) {
      out(`     Login HTTPS:   docker logs vpsdash_tailscale 2>&1 | grep -i login`);
    }
  }
  out(`  Status:           ${color.cyan('vpsdash status')}`);
  out(`  Cek update:       ${color.cyan('vpsdash update --check')}`);
  out('');
  if (o.terminal) {
    note('Layanan Terminal dipasang sebagai systemd user service. Cek: vpsdash term status');
  } else if (o.noTerm) {
    note('Layanan Terminal tidak diperbarui (--no-term).');
  }
  if (o.sync) {
    note('Auto-sync aktif. Pantau: docker logs -f vpsdash_sync');
  }
  note('Ubah komponen kapan saja lewat VD_FEATURES di .env lalu jalankan "vpsdash up".');
  out('');
  out(`  ${color.dim('Dibuat oleh')} ${color.bold(AUTHOR)}`);
  out('');
}

export async function setup(opts = {}) {
  const dir = path.resolve(expandHome(opts.dir || path.join(os.homedir(), 'vps-dashboard')));
  const exists = fs.existsSync(path.join(dir, 'docker-compose.yml'));
  if (exists && !opts.force) {
    die(
      `Sudah ada instalasi di ${dir}. Untuk memperbarui file, jalankan "vpsdash update"; ` +
        'atau pakai --force untuk menimpa template (file .env dipertahankan).',
    );
  }

  welcome(pkgVersion());
  preflight({ soft: !!opts.dryRun });

  const home = os.homedir();
  const terminalAvailable = hasSystemdUser();
  const routerAvailable = hasRouterNetwork(ROUTER_NETWORK);

  // Pilihan komponen: --features=a,b (persis), --minimal, atau --notify /
  // --no-notify dan sejenisnya untuk menimpa satu per satu.
  let features = defaultFeatures({ terminalAvailable });
  if (opts.minimal) features = [];
  if (typeof opts.features === 'string') features = normalizeFeatureList(opts.features);
  for (const f of SELECTABLE_FEATURES) {
    if (typeof opts[f.id] === 'boolean') {
      features = features.filter((id) => id !== f.id);
      if (opts[f.id]) features.push(f.id);
    }
  }
  if (opts.noTerm) features = features.filter((id) => id !== 'terminal');
  features = normalizeFeatureList(features);

  const o = await collectOptions({
    yes: !!opts.yes || !!opts.dryRun,
    dir,
    port: Number(opts.port || 24817),
    tz: opts.tz || detectTimezone(),
    features,
    terminalAvailable,
    tailscale: opts.tailscale ?? hasTailscale(),
    tailscaleHttps: opts.tailscaleHttps ?? false,
    router: opts.router ?? (features.includes('airouter') && routerAvailable),
    routerAvailable,
    routerNetwork: ROUTER_NETWORK,
    protected: opts.protected || '',
    homeDir: opts.homeDir || home,
    sync: !!opts.syncRemote,
    syncRemote: opts.syncRemote || '',
    syncKey: opts.syncKey || path.join(home, '.ssh'),
    gitAvailable: !!which('git'),
  });
  o.dir = path.resolve(expandHome(o.dir));
  o.features = normalizeFeatureList(o.features ?? features);
  o.terminal = o.features.includes('terminal');
  if (!o.features.includes('airouter')) o.router = false;
  if (!Number.isInteger(o.port) || o.port < 1 || o.port > 65535) die(`Port tidak valid: ${o.port}`);
  if (fs.existsSync(path.join(o.dir, 'docker-compose.yml')) && !opts.force) {
    die(`Sudah ada instalasi di ${o.dir}. Gunakan "vpsdash update", atau --force untuk menimpa template.`);
  }
  if (o.tailscaleHttps) o.tailscale = true;
  if (o.tailscale) o.tailscaleHosts = tailscaleNames();
  if (o.router && !hasRouterNetwork(o.routerNetwork || ROUTER_NETWORK)) {
    warn(`Network ${ROUTER_NETWORK} tidak ada; integrasi AI Router dilewati.`);
    o.router = false;
  }
  if (o.sync && !o.syncRemote) die('Auto-sync dipilih tetapi remote repo kosong.');
  if (o.sync) {
    if (/github\.com[:/]fauzanalif13\/vps-dashboard(\.git)?$/i.test(o.syncRemote)) {
      die(
        'Jangan memakai repo vpsdash publik ini untuk auto-sync: perubahan lokal Anda akan di-push ke sana. ' +
          'Buat repo sendiri, lalu pakai --sync-remote git@github.com:ANDA/repo-anda.git.',
      );
    }
    const kd = path.resolve(expandHome(o.syncKey));
    if (!fs.existsSync(kd)) die(`Folder deploy key tidak ada: ${kd}`);
    if (!fs.existsSync(path.join(kd, 'known_hosts'))) {
      warn(`known_hosts tidak ada di ${kd}; sync akan gagal sampai dibuat (mis. ssh-keyscan github.com).`);
    }
  }

  const uid = process.getuid ? process.getuid() : 1000;
  const gid = process.getgid ? process.getgid() : 1000;
  const dockerGid = dockerSocketGid();

  if (opts.dryRun) {
    out(color.yellow('\nDRY RUN: file akan ditulis, perintah Docker tidak dijalankan.\n'));
  }

  fs.mkdirSync(o.dir, { recursive: true });
  note(`Menyalin file dashboard ke ${o.dir} ...`);
  copyTemplate(PKG_ROOT, o.dir, { dryRun: false });

  const envFile = path.join(o.dir, '.env');
  if (!fs.existsSync(envFile) || opts.forceEnv) {
    const text = `${buildEnvText(o, { uid, gid, dockerGid, home }).join('\n')}\n`;
    fs.writeFileSync(envFile, text, { mode: 0o600 });
    ok(`.env dibuat (${envFile})`);
  } else {
    note('.env sudah ada; dipertahankan.');
  }

  if (o.sync) ensureGitRepo(o.dir, o.syncRemote);

  // Create the terminal socket folder as the user. If compose is left to
  // create it, Docker would make it root-owned and `vpsdash term install`
  // could no longer chmod it.
  const termDir = path.join(home, '.local', 'state', 'vpsdash-term');
  try {
    fs.mkdirSync(termDir, { recursive: true });
    fs.chmodSync(termDir, 0o711);
  } catch (e) {
    warn(`Tidak bisa menyiapkan ${termDir}: ${firstLine(e.message)}`);
  }

  if (opts.dryRun) {
    out('');
    note('Perintah yang akan dijalankan:');
    run('docker', ['compose', 'up', '-d', '--build'], { cwd: o.dir, dryRun: true });
    if (o.terminal) run('sh', ['deploy/term/install.sh'], { cwd: o.dir, dryRun: true });
    printDone(o.dir, o);
    return;
  }

  dockerCompose(o.dir, ['up', '-d', '--build']);

  if (o.terminal) {
    try {
      note('Memasang layanan Terminal ...');
      run('sh', ['deploy/term/install.sh'], { cwd: o.dir });
    } catch (e) {
      warn(`Layanan Terminal gagal dipasang: ${firstLine(e.message)}`);
      warn('Dashboard tetap jalan; ulangi dengan "vpsdash term install".');
    }
  }

  let latest = null;
  try {
    latest = await latestCommit();
  } catch {
    // Offline is fine; update check falls back to the install time.
  }
  await stampRelease(o.dir, latest);
  printDone(o.dir, o);
}

export async function update(opts = {}) {
  const dir = resolveDir(opts.dir);
  if (!fs.existsSync(path.join(dir, 'docker-compose.yml')) || !fs.existsSync(path.join(dir, '.env'))) {
    die(`Tidak menemukan instalasi (docker-compose.yml + .env) di ${dir}. Jalankan "vpsdash setup" dulu.`);
  }

  const rel = readRelease(dir);
  let check;
  try {
    check = await checkUpdate(dir);
  } catch (e) {
    die(`Gagal memeriksa update: ${e.message}`);
  }

  if (opts.check) {
    out('');
    out(color.bold('Status versi'));
    out(`  Terpasang : ${rel ? `v${rel.version || '?'} · ${String(rel.commit || '').slice(0, 7) || 'tanpa commit'} · ${fmtDate(rel.installedAt)}` : 'tidak diketahui'}`);
    if (check.latest) {
      out(`  GitHub    : main · ${check.latest.short} · ${fmtDate(check.latest.date)}`);
      out(`  Perubahan : ${firstLine(check.latest.message)}`);
      if (check.changed) out(`\n${color.yellow('Update tersedia.')} Jalankan: ${color.cyan('vpsdash update')}`);
      else ok('Sudah versi terbaru.');
    } else {
      warn(`Tidak bisa membaca GitHub: ${check.error?.message || 'tidak diketahui'}`);
    }
    out('');
    return;
  }

  if (check.latest && !check.changed && !opts.force) {
    ok('Sudah versi terbaru.');
    return;
  }

  preflight();
  need('tar', 'Pasang tar (biasanya sudah ada).');

  let proceed = !!opts.yes;
  if (!proceed && process.stdin.isTTY) {
    const readline = await import('node:readline/promises');
    const rl = readline.createInterface({ input: process.stdin, output: process.stdout });
    const a = (await rl.question(`${color.cyan('?')} Perbarui file di ${dir} dari GitHub main? (Y/n): `)).trim().toLowerCase();
    rl.close();
    proceed = a === '' || ['y', 'ya', 'yes'].includes(a);
  }
  if (!proceed) {
    note('Dibatalkan.');
    return;
  }

  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'vpsdash-update-'));
  try {
    note('Mengunduh versi terbaru dari GitHub ...');
    const archive = path.join(tmp, 'main.tar.gz');
    await downloadTarball(archive);
    const src = path.join(tmp, 'src');
    fs.mkdirSync(src);
    run('tar', ['-xzf', archive, '-C', src, '--strip-components=1']);
    if (!fs.existsSync(path.join(src, 'docker-compose.yml')) || !fs.existsSync(path.join(src, 'internal'))) {
      die('Arsip GitHub tidak berisi file dashboard yang diharapkan.');
    }
    note('Menyalin file baru (file .env dan data dipertahankan) ...');
    copyTemplate(src, dir);

    dockerCompose(dir, ['up', '-d', '--build']);

    const unit = path.join(os.homedir(), '.config', 'systemd', 'user', 'vpsdash-term.service');
    if (!opts.noTerm && fs.existsSync(unit)) {
      try {
        note('Memperbarui layanan Terminal ...');
        run('sh', ['deploy/term/install.sh'], { cwd: dir });
      } catch (e) {
        warn(`Layanan Terminal tidak diperbarui: ${firstLine(e.message)}`);
      }
    }

    let latest = check.latest;
    if (!latest) {
      try {
        latest = await latestCommit();
      } catch {
        // ignore
      }
    }
    await stampRelease(dir, latest);
    const envNow = readEnv(dir);
    printDone(
      dir,
      {
        port: envNow.VD_PORT,
        features: normalizeFeatureList(envNow.VD_FEATURES),
        tailscale: false,
        terminal: !opts.noTerm && fs.existsSync(unit),
        noTerm: opts.noTerm,
        sync: false,
      },
      { updated: true },
    );
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true });
  }
}

export function routerToggle(on, opts = {}) {
  const dir = resolveDir(opts.dir);
  if (!fs.existsSync(path.join(dir, '.env'))) die(`Tidak ada .env di ${dir}.`);
  const network = readEnv(dir).VD_ROUTER_NETWORK || ROUTER_NETWORK;

  if (on) {
    if (!hasRouterNetwork(network)) {
      die(
        `Network ${network} tidak ada. Jalankan AI Router lebih dulu (cd ~/ai-router && docker compose up -d), ` +
          'lalu ulangi perintah ini.',
      );
    }
    if (!fs.existsSync(path.join(dir, ROUTER_OVERRIDE))) {
      die(`File ${ROUTER_OVERRIDE} tidak ada; jalankan "vpsdash update" dulu.`);
    }
    const cur = readEnv(dir).COMPOSE_FILE || '';
    const files = cur.split(':').filter(Boolean);
    if (!files.includes(ROUTER_OVERRIDE)) files.push(ROUTER_OVERRIDE);
    setEnvKey(dir, 'COMPOSE_FILE', files.join(':'));
    setEnvKey(dir, 'VD_ROUTER_NETWORK', network);
    dockerCompose(dir, ['up', '-d', 'panel']);
    ok(`Panel bergabung ke network ${network}.`);
  } else {
    const cur = (readEnv(dir).COMPOSE_FILE || '').split(':').filter((f) => f && f !== ROUTER_OVERRIDE);
    setEnvKey(dir, 'COMPOSE_FILE', cur.length ? cur.join(':') : null);
    dockerCompose(dir, ['up', '-d', 'panel']);
    ok('Panel dilepas dari network AI Router.');
  }
}

export function status(opts = {}) {
  const dir = resolveDir(opts.dir);
  const rel = readRelease(dir);
  out('');
  out(color.bold('VPS Dashboard'));
  out(`  Folder     ${dir}`);
  out(`  Versi      ${rel ? `v${rel.version || '?'} · ${String(rel.commit || '').slice(0, 7) || 'tanpa commit'} · ${fmtDate(rel.installedAt)}` : 'tidak diketahui'}`);
  const env = readEnv(dir);
  out(`  Port       127.0.0.1:${env.VD_PORT || 24817}`);
  out(`  Profil     ${env.COMPOSE_PROFILES || '(default)'}`);
  out('');
  const r = capture('docker', ['compose', 'ps'], { cwd: dir });
  if (r.ok) out(r.out || '(tidak ada container)');
  else warn(r.err || 'tidak bisa menjalankan docker compose ps');
  out('');
  out(`Cek update: ${color.cyan('vpsdash update --check')}    Token: ${color.cyan('vpsdash token')}`);
  out('');
}

export function token(opts = {}) {
  const dir = resolveDir(opts.dir);
  const r = capture('docker', ['logs', 'vpsdash_panel'], { cwd: dir });
  const text = `${r.out}\n${r.err}`;
  const matches = [...text.matchAll(/token[=:]\s*([A-Za-z0-9_-]{6,})/gi)].map((m) => m[1]);
  if (matches.length) {
    out('');
    out(`${color.bold('Token setup:')} ${matches[matches.length - 1]}`);
    out('');
    return;
  }
  warn('Token setup tidak ditemukan di log. Token hanya dicetak saat admin pertama belum ada.');
  note('Jika semua admin hilang: vpsdash down && docker volume rm vpsdash_panel-data && vpsdash up');
}

export function installTerminal(opts = {}) {
  const dir = resolveDir(opts.dir);
  run('sh', ['deploy/term/install.sh'], { cwd: dir });
}

export function termStatus() {
  const r = capture('systemctl', ['--user', 'status', 'vpsdash-term', '--no-pager'], { timeout: 10000 });
  out(r.out || r.err);
  if (!r.ok) process.exitCode = 1;
}

export function termLogs() {
  run('journalctl', ['--user', '-u', 'vpsdash-term', '-f', '-n', '100']);
}

export function composeAction(action, opts = {}) {
  const dir = resolveDir(opts.dir);
  const args = { up: ['up', '-d'], down: ['down'], restart: ['restart'], build: ['build'] }[action];
  if (!args) die(`aksi compose tidak dikenal: ${action}`);
  dockerCompose(dir, args);
}

export function logs(service, opts = {}) {
  const dir = resolveDir(opts.dir);
  const args = ['logs', '-f', '--tail', '200'];
  if (service && service !== 'all' && service !== '-f') args.push(service);
  dockerCompose(dir, args);
}

export function help() {
  out(`
${color.bold('vpsdash')} — dashboard VPS yang dipasang lewat npm
${color.dim('by')} ${color.bold(AUTHOR)}

${color.bold('Pemakaian')}
  vpsdash                    pasang baru (sama dengan "vpsdash setup")
  vpsdash setup [opsi]       pasang dashboard baru + pilih komponen
  vpsdash update [--check]   perbarui dari GitHub (main)
  vpsdash update --no-term   perbarui tanpa me-restart layanan Terminal
  vpsdash status             ringkasan instalasi + status container
  vpsdash token              tampilkan token setup
  vpsdash logs [service]     ikuti log (panel/agent/...)
  vpsdash up | down | restart | build
  vpsdash term install|status|logs
  vpsdash router on|off      gabung/lepas network AI Router
  vpsdash help | version

${color.bold('Komponen (sidebar) yang bisa dipilih saat setup')}
  notify, monitor, docker, files, clean, db, backups, restore,
  terminal, airouter, activity, docs
  Ringkasan & Pengaturan selalu aktif; komponen yang tidak dipilih
  tidak muncul di sidebar.

${color.bold('Opsi setup')}
  --dir <path>           folder instalasi (default ~/vps-dashboard)
  --port <port>          port loopback (default 24817)
  --tz <zona>            zona waktu (default dari sistem)
  --features <a,b,...>   komponen yang dipasang (mis. docker,files,terminal)
  --minimal              hanya Ringkasan & Pengaturan
  --notify / --no-notify (berlaku untuk semua komponen di atas)
  --tailscale            aktifkan akses Tailscale
  --tailscale-https      + container HTTPS Tailscale
  --terminal             pasang layanan Terminal (systemd user)
  --router               gabung network ai-router_default
  --sync-remote <ssh>    aktifkan auto-sync ke repo GitHub Anda
  --sync-key <dir>       folder deploy key + known_hosts
  --protected <a,b>      container yang dilindungi (admin saja)
  --yes                  non-interaktif (pakai default)
  --force                timpa template yang sudah ada (tetap simpan .env)
  --dry-run              tulis file, jangan jalankan Docker

${color.bold('Contoh')}
  npm install -g github:fauzanalif13/vps-dashboard
  vpsdash
  vpsdash token

  vpsdash setup --features docker,files,backups,terminal --tailscale
  vpsdash setup --yes --tailscale --terminal
  vpsdash update --check
`);
}
