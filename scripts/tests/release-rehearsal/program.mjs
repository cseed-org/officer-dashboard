import { spawn, spawnSync } from 'node:child_process';
import { once } from 'node:events';
import { basename } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';

// Only programs run in the isolated fixture environment get this diagnostic.
// Never print their arguments, the checkout path or GitHub workflow commands.
function failure(exe, reason, output, cwd) {
  const lines = output.trimEnd().split(/\r?\n/).slice(-10)
    .map(line => '  | ' + line.replaceAll(cwd, '<work>').replaceAll('::', ': :').slice(-400));
  return Error([basename(exe) + ' ' + reason, ...lines].join('\n'));
}

export function run(exe, args, options) {
  const result = spawnSync(exe, args, { ...options, timeout: 30000, encoding: 'utf8' });
  if (result.status !== 0) {
    throw failure(exe, (args[0] ?? 'seed') + ' failed', (result.stdout ?? '') + (result.stderr ?? ''), options.cwd);
  }
}

export async function serve(exe, options, args = ['serve']) {
  const child = spawn(exe, args, options);
  let tail = '';
  for (const stream of [child.stdout, child.stderr]) {
    stream.setEncoding('utf8').on('data', chunk => { tail = (tail + chunk).slice(-8192); });
  }
  // Wait for the pipes to drain too, including a migration error just before exit.
  let closed = false;
  const stopped = once(child, 'close').then(([code]) => code, () => -1).finally(() => { closed = true; });
  let healthy = false;
  for (let i = 0; i < 100; i++) {
    await delay(100);
    if (closed || child.exitCode !== null || child.signalCode) break;
    if (spawnSync(exe, ['healthcheck'], { ...options, timeout: 3000 }).status === 0) {
      healthy = true;
      break;
    }
  }
  child.kill('SIGTERM');
  const code = await stopped;
  if (!healthy) throw failure(exe, 'failed to become healthy', tail, options.cwd);
  if (code !== 0) throw failure(exe, 'did not exit cleanly', tail, options.cwd);
}
