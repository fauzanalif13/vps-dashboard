import { fileURLToPath } from 'node:url';

// Package root: the folder that holds package.json, Dockerfile, internal/, ...
export const PKG_ROOT = fileURLToPath(new URL('..', import.meta.url));
