// Sapaan singkat setelah `npm install -g` / `npx`. Tidak pernah menggagalkan
// pemasangan npm.
import { AUTHOR } from './brand.js';
import { color, out } from './util.js';

try {
  if (process.stdout.isTTY && !process.env.VPSDASH_SILENT) {
    out('');
    out(`  ${color.cyan('◆')} ${color.bold('VPS Dashboard')} ${color.dim('terpasang — by')} ${color.bold(AUTHOR)}`);
    out(`  ${color.green('Selamat datang!')} Jalankan ${color.cyan('vpsdash')} untuk mulai memasang.`);
    out('');
  }
} catch {
  // diam saja
}
