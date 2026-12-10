import fs from 'node:fs';
import path from 'node:path';

// Everything needed to build and run the dashboard. The npm package also ships
// the CLI itself (bin/ and lib/), which should not land in the install folder.
export const TEMPLATE_PATHS = [
  'Dockerfile',
  '.dockerignore',
  '.gitignore',
  'docker-compose.yml',
  'go.mod',
  'go.sum',
  'main.go',
  'internal',
  'deploy',
  '.env.example',
  'README.md',
  'LICENSE',
];

const EXECUTABLES = [
  'deploy/term/install.sh',
  'deploy/tailscale/run.sh',
  'deploy/sync/sync.sh',
];

function excluded(rel) {
  return (
    /(^|\/)(node_modules|\.git)(\/|$)/.test(rel) ||
    /(^|\/)\.env$/.test(rel) ||
    (/(^|\/)\.env\.[^/]+$/.test(rel) && !/(^|\/)\.env\.example$/.test(rel)) ||
    /(^|\/)\.vpsdash-release\.json$/.test(rel) ||
    /(^|\/)package-lock\.json$/.test(rel) ||
    /(^|\/)deploy\/sync\/no-keys(\/|$)/.test(rel)
  );
}

export function copyTemplate(srcRoot, dest, { dryRun = false } = {}) {
  const copied = [];
  for (const rel of TEMPLATE_PATHS) {
    const src = path.join(srcRoot, rel);
    if (!fs.existsSync(src)) continue;
    const target = path.join(dest, rel);
    if (dryRun) {
      copied.push(rel);
      continue;
    }
    fs.mkdirSync(path.dirname(target), { recursive: true });
    fs.cpSync(src, target, {
      recursive: true,
      force: true,
      errorOnExist: false,
      // Compare against the package root, not the absolute path: a global npm
      // install lives inside .../lib/node_modules/vpsdash, and its own
      // node_modules folder must not hide every template file.
      filter: (s) => !excluded(path.relative(srcRoot, s).split(path.sep).join('/')),
    });
    copied.push(rel);
  }
  if (!dryRun) {
    for (const rel of EXECUTABLES) {
      const f = path.join(dest, rel);
      if (fs.existsSync(f)) fs.chmodSync(f, 0o755);
    }
  }
  return copied;
}
