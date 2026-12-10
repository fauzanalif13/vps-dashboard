import fs from 'node:fs';
import path from 'node:path';

function realLine(line) {
  const m = /^([A-Za-z_][A-Za-z0-9_]*)=(.*)$/.exec(line);
  if (!m) return null;
  let value = m[2];
  if ((value.startsWith('"') && value.endsWith('"')) || (value.startsWith("'") && value.endsWith("'"))) {
    value = value.slice(1, -1);
    if (m[2].startsWith('"')) value = value.replace(/\\"/g, '"').replace(/\\\\/g, '\\');
  }
  return { key: m[1], value };
}

export function readEnv(dir) {
  const file = path.join(dir, '.env');
  const out = {};
  let text = '';
  try {
    text = fs.readFileSync(file, 'utf8');
  } catch {
    return out;
  }
  for (const line of text.split('\n')) {
    const kv = realLine(line.trim());
    if (kv) out[kv.key] = kv.value;
  }
  return out;
}

export function envValue(value) {
  const s = String(value);
  if (s === '') return '';
  if (/[\s#'"\\]/.test(s)) return `"${s.replace(/\\/g, '\\\\').replace(/"/g, '\\"')}"`;
  return s;
}

// Set (or remove, with value === null) one key while keeping comments and the
// order of the rest of the file.
export function setEnvKey(dir, key, value) {
  const file = path.join(dir, '.env');
  let text = '';
  try {
    text = fs.readFileSync(file, 'utf8');
  } catch {
    text = '';
  }
  const lines = text.split('\n');
  const re = new RegExp(`^${key}=`);
  const idx = lines.findIndex((l) => re.test(l));
  if (value === null) {
    if (idx >= 0) lines.splice(idx, 1);
  } else if (idx >= 0) {
    lines[idx] = `${key}=${envValue(value)}`;
  } else {
    if (lines.length && lines[lines.length - 1] === '') lines.pop();
    lines.push(`${key}=${envValue(value)}`);
    lines.push('');
  }
  const out = `${lines.join('\n').replace(/\n+$/, '')}\n`;
  fs.writeFileSync(file, out, { mode: 0o600 });
}

export function ensureEnvFile(dir, lines) {
  const file = path.join(dir, '.env');
  if (fs.existsSync(file)) return false;
  fs.writeFileSync(file, `${lines.join('\n').replace(/\n+$/, '')}\n`, { mode: 0o600 });
  return true;
}
