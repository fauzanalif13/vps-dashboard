import fs from 'node:fs';
import https from 'node:https';
import path from 'node:path';

export const OWNER = 'fauzanalif13';
export const REPO = 'vps-dashboard';
export const BRANCH = 'main';
export const RELEASE_FILE = '.vpsdash-release.json';

const UA = 'vpsdash-cli (+https://github.com/fauzanalif13/vps-dashboard)';

function getBuffer(url, { timeout = 15000, redirects = 5, headers = {} } = {}) {
  return new Promise((resolve, reject) => {
    const req = https.get(url, { headers: { 'User-Agent': UA, Accept: 'application/vnd.github+json', ...headers } }, (res) => {
      const status = res.statusCode || 0;
      if (status >= 300 && status < 400 && res.headers.location && redirects > 0) {
        res.resume();
        const next = new URL(res.headers.location, url).toString();
        resolve(getBuffer(next, { timeout, redirects: redirects - 1, headers }));
        return;
      }
      const chunks = [];
      res.on('data', (c) => chunks.push(c));
      res.on('end', () => {
        const body = Buffer.concat(chunks);
        if (status !== 200) {
          const text = body.toString('utf8').slice(0, 400);
          reject(new Error(`GitHub menjawab HTTP ${status}${text ? `: ${text}` : ''}`));
          return;
        }
        resolve(body);
      });
    });
    req.on('error', reject);
    req.setTimeout(timeout, () => req.destroy(new Error(`timeout menghubungi ${url}`)));
  });
}

export async function latestCommit({ branch = BRANCH } = {}) {
  const url = `https://api.github.com/repos/${OWNER}/${REPO}/commits/${branch}`;
  const raw = await getBuffer(url);
  let data;
  try {
    data = JSON.parse(raw.toString('utf8'));
  } catch {
    throw new Error('jawaban GitHub bukan JSON');
  }
  if (data.message && !data.sha) {
    throw new Error(`GitHub: ${data.message}`);
  }
  return {
    sha: data.sha,
    short: String(data.sha || '').slice(0, 7),
    date: data.commit?.committer?.date || data.commit?.author?.date || null,
    message: data.commit?.message || '',
    url: data.html_url || `https://github.com/${OWNER}/${REPO}/commit/${data.sha}`,
  };
}

export async function downloadTarball(dest, { branch = BRANCH } = {}) {
  const url = `https://codeload.github.com/${OWNER}/${REPO}/tar.gz/refs/heads/${branch}`;
  const buf = await getBuffer(url, { timeout: 60000 });
  if (buf.length < 1024) throw new Error('arsip GitHub terlalu kecil; unduhan gagal');
  fs.mkdirSync(path.dirname(dest), { recursive: true });
  fs.writeFileSync(dest, buf);
  return dest;
}

export function readRelease(dir) {
  try {
    return JSON.parse(fs.readFileSync(path.join(dir, RELEASE_FILE), 'utf8'));
  } catch {
    return null;
  }
}

export function writeRelease(dir, data) {
  fs.writeFileSync(path.join(dir, RELEASE_FILE), `${JSON.stringify(data, null, 2)}\n`);
}

export async function checkUpdate(dir) {
  const installed = readRelease(dir);
  let latest = null;
  let error = null;
  try {
    latest = await latestCommit();
  } catch (e) {
    error = e;
  }
  let changed = false;
  if (latest) {
    if (installed?.commit && latest.sha) {
      changed = installed.commit !== latest.sha;
    } else if (latest.date && installed?.installedAt) {
      changed = new Date(latest.date) > new Date(installed.installedAt);
    } else {
      changed = true;
    }
  }
  return { installed, latest, changed, error };
}
