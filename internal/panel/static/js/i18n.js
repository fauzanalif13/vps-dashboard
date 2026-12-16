// Interface language (Indonesian / English).
//
// Source strings in the code are Indonesian and double as the dictionary key:
//   t('Simpan')                        -> 'Simpan' (id) / 'Save' (en)
//   t('{n} dari {total}', { n, total }) -> placeholders in {braces}
// Dictionaries live in i18n/en/*.js (one per page). A key with no English
// entry falls back to the Indonesian text, so a missing entry never breaks the
// UI. t() must be called while rendering, never at module load, so a language
// switch (which re-renders the page) takes effect.
import common from './i18n/en/common.js';
import overview from './i18n/en/overview.js';
import activity from './i18n/en/activity.js';
import backups from './i18n/en/backups.js';
import restore from './i18n/en/restore.js';
import clean from './i18n/en/clean.js';
import docker from './i18n/en/docker.js';
import files from './i18n/en/files.js';
import db from './i18n/en/db.js';
import terminal from './i18n/en/terminal.js';
import airouter from './i18n/en/airouter.js';
import settings from './i18n/en/settings.js';
import docs from './i18n/en/docs.js';
import server from './i18n/en/server.js';
import monitor from './i18n/en/monitor.js';
import notify from './i18n/en/notify.js';
import assistant from './i18n/en/assistant.js';

const EN = Object.assign({}, common, overview, activity, backups, restore, clean, docker, files, db, terminal, airouter, settings, docs, server, monitor, notify, assistant);

const LANGS = ['id', 'en'];
let lang = 'id';
try {
  const saved = localStorage.getItem('vd.lang');
  if (LANGS.includes(saved)) lang = saved;
  else if ((navigator.language || '').toLowerCase().startsWith('en')) lang = 'en';
} catch { /* storage blocked: stay on the default */ }
document.documentElement.lang = lang;

export const getLang = () => lang;
export const locale = () => (lang === 'en' ? 'en-US' : 'id-ID');

export function setLang(l) {
  if (!LANGS.includes(l) || l === lang) return;
  lang = l;
  try { localStorage.setItem('vd.lang', l); } catch { /* ignore */ }
  document.documentElement.lang = l;
}

const fill = (s, v) => (v ? s.replace(/\{(\w+)\}/g, (m, k) => (k in v ? String(v[k]) : m)) : s);

// The same Indonesian word can need different English ("Masuk" = sign in / in).
// Add a context after "¦" to tell them apart: t('Masuk¦in'). Indonesian output
// drops the context; English looks up the full key.
const CTX = '¦';
const stripCtx = (s) => { const i = s.indexOf(CTX); return i < 0 ? s : s.slice(0, i); };

export function t(src, vars) {
  const s = lang === 'en' && Object.prototype.hasOwnProperty.call(EN, src) ? EN[src] : stripCtx(src);
  return fill(s, vars);
}

// Server-side messages (errors from the Go panel/agent) are Indonesian. Exact
// matches come from the dictionary; messages with values in them are matched
// by the regular expressions in SERVER_PATTERNS (see i18n/en/server.js).
export function tr(msg) {
  if (lang !== 'en' || typeof msg !== 'string') return msg;
  if (Object.prototype.hasOwnProperty.call(EN, msg)) return EN[msg];
  for (const [re, out] of server_patterns()) {
    const m = re.exec(msg);
    if (m) return out.replace(/\$(\d)/g, (x, i) => m[+i] ?? '');
  }
  return msg;
}
function server_patterns() { return Array.isArray(EN.__patterns) ? EN.__patterns : []; }

// Display headings put the last part in italics (<em>). The translated string
// marks the split with "|":  titleParts(t('Server kamu |aman.')) -> ['Server kamu ', 'aman.']
export function titleParts(s) {
  const i = s.indexOf('|');
  return i < 0 ? [s, ''] : [s.slice(0, i), s.slice(i + 1)];
}
