import { color, out } from './util.js';

export const AUTHOR = 'Fauzan Alif Anwar';

export function banner(version = '') {
  const v = version ? color.dim(` v${version}`) : '';
  out('');
  out(`  ${color.cyan('◆')} ${color.bold('VPS Dashboard')}${v}`);
  out(`    ${color.dim('Panel server pribadi — Docker, Berkas, Terminal, Database, Backup, Notifikasi')}`);
  out(`    ${color.dim('by')} ${color.bold(AUTHOR)}`);
  out('');
}

export function welcome(version = '') {
  banner(version);
  out(`  ${color.green('Selamat datang!')} ${color.dim('Mari siapkan dashboard VPS Anda — cukup jawab beberapa pertanyaan.')}`);
  out('');
}

export function watermark() {
  return `${color.dim('by')} ${color.bold(AUTHOR)}`;
}
