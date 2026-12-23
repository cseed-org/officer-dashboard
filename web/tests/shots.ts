import { existsSync, realpathSync } from 'node:fs';

export function shotsDir(name: string): string {
  return ['1', name].includes(process.env.SHOTS ?? '') ? `tmp/shots/${name}` : '';
}

/**
 * Where looks.spec.ts saves (SHOTS=looks-<name>, else nothing), and the run it compares with (AGAINST=looks-<name>).
 * Throws rather than compare nothing, or save over the run it compares with.
 */
export function looksDirs(env: Record<string, string | undefined> = process.env, root = 'tmp/shots'): { dir: string; base: string } {
  const { SHOTS = '', AGAINST = '' } = env;
  if (!AGAINST && !SHOTS.startsWith('looks-')) return { dir: '', base: '' };
  // A plain name has one spelling, but for upper and lower case.
  const plain = /^looks-[\w-]+$/;
  if (!plain.test(SHOTS)) throw new Error(`SHOTS="${SHOTS}": give the run a name like looks-after (letters, digits, _ and -).`);
  if (AGAINST && !plain.test(AGAINST)) throw new Error(`AGAINST="${AGAINST}": name an earlier run, like looks-before.`);
  const dir = `${root}/${SHOTS}`;
  const base = AGAINST && `${root}/${AGAINST}`;
  const real = (path: string) => (existsSync(path) ? realpathSync.native(path) : path).toLowerCase();
  if (base && real(dir) === real(base)) throw new Error(`SHOTS and AGAINST are both ${AGAINST}: save this run under another name.`);
  return { dir, base };
}
