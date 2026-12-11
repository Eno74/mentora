// Builds what the app bundles besides itself, before `tauri dev` and `tauri build`:
// the page (web/dist, bundled as a resource) and the backend (cmd/mentora, bundled as the sidecar
// binaries/mentora-core-<target triple>). Paths are taken from this file, not the working directory.
import { execFileSync, execSync } from 'node:child_process';
import { mkdirSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const desktop = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const repo = resolve(desktop, '..');

function run(command, args, env = process.env) {
  execFileSync(command, args, { cwd: repo, env, stdio: 'inherit' });
}

// Tauri says which target it builds for; without it (run by hand) it is this machine.
const triple =
  process.env.TAURI_ENV_TARGET_TRIPLE || execFileSync('rustc', ['--print', 'host-tuple'], { encoding: 'utf8' }).trim();
const goos = triple.includes('windows') ? 'windows' : triple.includes('apple') ? 'darwin' : 'linux';
const goarch = triple.startsWith('aarch64') ? 'arm64' : 'amd64';

// npm is a .cmd file on Windows, which only a shell starts; the command is fixed text.
execSync('npm --prefix web run build', { cwd: repo, stdio: 'inherit' });

// -H=windowsgui: no console window for the backend. The Google OAuth client (Drive) comes from the
// environment of the build, never from the repository.
const ldflags = ['-s', '-w'];
if (goos === 'windows') ldflags.push('-H=windowsgui');
for (const [name, variable] of [
  ['googleClientID', 'MENTORA_GOOGLE_CLIENT_ID'],
  ['googleClientSecret', 'MENTORA_GOOGLE_CLIENT_SECRET'],
]) {
  const value = process.env[variable];
  if (value) ldflags.push(`-X=main.${name}=${value}`);
}
if (!process.env.MENTORA_GOOGLE_CLIENT_ID) {
  console.warn('prepare: MENTORA_GOOGLE_CLIENT_ID is not set; this build cannot connect Google Drive.');
}
const out = join(desktop, 'src-tauri', 'binaries', `mentora-core-${triple}${goos === 'windows' ? '.exe' : ''}`);
mkdirSync(dirname(out), { recursive: true });
run('go', ['build', '-trimpath', `-ldflags=${ldflags.join(' ')}`, '-o', out, './cmd/mentora'], {
  ...process.env,
  CGO_ENABLED: '0',
  GOOS: goos,
  GOARCH: goarch,
});
