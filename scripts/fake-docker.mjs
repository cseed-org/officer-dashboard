// Preloaded (node --import) by update-rehearsal.test.mjs: every `docker` call the rehearsal
// makes is answered and logged here, so the test never reaches a Docker daemon. Compose's
// project name is resolved as Compose does it: -p, then COMPOSE_PROJECT_NAME from the
// process, then from the env files, then the compose file's own `name`. The image wrappers the
// rehearsal writes are run for real, with `sh`, against a text file standing in for the database.
// Wrangler is not started either.
import childProcess from 'node:child_process';
import { EventEmitter } from 'node:events';
import { appendFileSync, copyFileSync, existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { syncBuiltinESMExports } from 'node:module';
import net from 'node:net';
import { dirname, resolve } from 'node:path';
import { parse } from 'yaml';

const { FAKE_DOCKER_LOG, FAKE_FOREIGN_FROM_CONFIG, FAKE_FOREIGN_VOLUME, FAKE_DRIVER_FAILS,
  FAKE_RESTORES_NOTHING, FAKE_C_NEVER_SERVES, FAKE_ROLLBACK_STARTS_A, FAKE_WORKER_EXITS, FAKE_BRIDGE } = process.env;
const log = (entry) => appendFileSync(FAKE_DOCKER_LOG, JSON.stringify(entry) + '\n');
const digest = (version) => `localhost:5003/dashboard@sha256:${version.toLowerCase().repeat(64)}`;
const versionOf = (image) => image.at(-1).toUpperCase();
const data = resolve(dirname(FAKE_DOCKER_LOG), 'data').replaceAll('\\', '/');
const live = `${data}/dashboard.db`;
mkdirSync(data);
const wrappers = {};
const dockerfiles = {};
let configCalls = 0;
let running;

const { execFileSync, spawnSync } = childProcess;
// Git for Windows does not put its sh on PATH.
const sh = process.platform === 'win32'
  ? resolve(execFileSync('git', ['--exec-path'], { encoding: 'utf8' }).trim(), '../../../bin/sh.exe') : 'sh';

// Runs an image's /app/dashboard; true when it exits 0.
function dashboard(image, command, database = live) {
  const program = `backup_test() {
  case "$BACKUP_REHEARSAL_MODE" in
    set) printf %s "$BACKUP_REHEARSAL_VERSION" > "$DATABASE" ;;
    probe) cat "$DATABASE"; echo; echo PASS ;;
  esac
}
${wrappers[versionOf(image)].replaceAll('/app/dashboard-real', 'true').replaceAll('/app/backup-test', 'backup_test').replaceAll('/data/', '"$DATA"/')}`;
  const { status, stderr, error } = spawnSync(sh, ['-c', program, 'dashboard', command],
    { encoding: 'utf8', env: { ...process.env, DATABASE: database, DATA: data } });
  if (error || stderr) throw error ?? new Error(stderr);
  if (command === 'serve') running = image;
  return status === 0;
}

const dotenv = (path) => Object.fromEntries(readFileSync(path, 'utf8').split(/\r?\n/)
  .filter((line) => line.includes('=')).map((line) => [line.slice(0, line.indexOf('=')), line.slice(line.indexOf('=') + 1)]));

function project(files, envFiles, env, flag) {
  const values = { ...Object.assign({}, ...envFiles.map(dotenv)), ...env };
  const text = files.map((file) => readFileSync(file, 'utf8')).join('\n')
    .replace(/\$\{(\w+)(?::([-?])([^}]*))?\}/g, (_, key, operator, rest) => {
      if (values[key]) return values[key];
      if (operator === '-') return rest;
      throw new Error(`compose: ${key} is not set`);
    });
  const config = parse(text, { merge: true });
  return { config, image: values.DASHBOARD_IMAGE, name: flag ?? (values.COMPOSE_PROJECT_NAME || config.name) };
}

function render({ config, name }) {
  const named = (entries = {}) => Object.fromEntries(Object.entries(entries)
    .map(([key, value]) => [key, { ...value, name: value?.name ?? `${name}_${key}` }]));
  for (const service of Object.values(config.services)) service.mem_limit = parseInt(service.mem_limit, 10) * 1024 * 1024;
  const rendered = { ...config, name, volumes: named(config.volumes), networks: named(config.networks) };
  if (FAKE_FOREIGN_FROM_CONFIG && configCalls >= Number(FAKE_FOREIGN_FROM_CONFIG)) rendered.name = 'officer-dashboard';
  if (FAKE_FOREIGN_VOLUME) rendered.volumes['dashboard-data'].name = 'officer-dashboard_dashboard-data';
  return rendered;
}

function compose(args, env) {
  const files = [], envFiles = [];
  let flag;
  while (args[0].startsWith('-')) {
    const [option, value] = args.splice(0, 2);
    if (option === '-f') files.push(value);
    else if (option === '--env-file') envFiles.push(value);
    else if (option === '-p') flag = value;
    else throw new Error(`fake docker: unexpected compose option ${option}`);
  }
  const resolved = project(files, envFiles, env, flag);
  log({ compose: args[0], project: resolved.name, image: resolved.image, networks: resolved.config.networks, args });
  if (args[0] === 'config') {
    configCalls++;
    return JSON.stringify(render(resolved));
  }
  if (args[0] === 'ps') return 'container-id';
  if (args[0] === 'up') dashboard(resolved.image, 'serve');
  if (args.includes('BACKUP_REHEARSAL_MODE=probe')) return `${readFileSync(live, 'utf8')}\nPASS`;
  if (args.some((arg) => /^BACKUP_REHEARSAL_MODE=(prepare|set)$/.test(arg))) {
    writeFileSync(live, args.find((arg) => arg.startsWith('BACKUP_REHEARSAL_VERSION=')).split('=')[1]);
  }
  const tested = args[args.indexOf('-f') + 1];
  if (args.includes('test') && !existsSync(tested.replace('/data/', `${data}/`))) throw new Error(`${tested} is missing`);
  return '';
}

function docker(args, env) {
  if (args[0] === 'compose') return compose(args.slice(1), env);
  log({ docker: args[0], args });
  if (args.includes('BACKUP_REHEARSAL_MODE=recipient')) return 'age1synthetic\nPASS';
  if (args.at(-1) === '/etc/hosts') return `127.0.0.1\tlocalhost\n${FAKE_BRIDGE ?? '192.0.2.1'}\thost.docker.internal`;
  if (args[0] === 'build' && args[1] === '-t') {
    wrappers[args[2].at(-1)] = readFileSync(resolve(args[3], 'dashboard-wrapper'), 'utf8');
    dockerfiles[args[2].at(-1)] = readFileSync(resolve(args[3], 'Dockerfile'), 'utf8');
  }
  if (args[0] === 'image' && args[1] === 'inspect') {
    // The base image (server/Dockerfile) sets this label to 1.
    const label = /^LABEL officerdashboard\.checkpoint="(.*)"$/m.exec(dockerfiles[args[2].at(-1)])?.[1] ?? '1';
    return JSON.stringify([{ RepoDigests: [digest(args[2].split(':').at(-1))], Config: { Labels: { 'officerdashboard.checkpoint': label } } }]);
  }
  if (args[0] === 'inspect') {
    return JSON.stringify([{
      Image: `sha256:${running.split(':').at(-1)}`,
      HostConfig: { ReadonlyRootfs: true, CapDrop: ['ALL'], Memory: 512 * 1024 * 1024, PidsLimit: 128 },
      Config: { Env: [] },
    }]);
  }
  return '';
}

// The container that runs scripts/update: it sees only its -e variables and the mounted folder.
function driver(args) {
  const env = Object.fromEntries(args.flatMap((arg, index) => args[index - 1] === '-e' ? [arg.split('=')] : []));
  const work = args.find((arg) => arg.endsWith(':/rehearsal')).slice(0, -':/rehearsal'.length);
  const image = args.at(-1);
  const state = resolve(work, 'prod-image.env');
  const { config, name, image: previous } = project([resolve(work, 'compose.cloudflare.yml')], [resolve(work, '.env'), state], env);
  log({ compose: 'update', project: name, image: previous, networks: config.networks, args });
  if (FAKE_DRIVER_FAILS) return [1, 'Update failed: CalledProcessError'];
  for (const [, module] of readFileSync(resolve(work, 'update.py'), 'utf8').matchAll(/^from (\w+) import/gm)) {
    const ours = existsSync(resolve(import.meta.dirname, `${module}.py`));
    if (ours && !existsSync(resolve(work, `${module}.py`))) return [1, `ModuleNotFoundError: No module named '${module}'`];
  }
  const rejected = resolve(work, 'rejected-prod-image');
  if (existsSync(rejected) && readFileSync(rejected, 'utf8') === image) return [0, ''];
  const checkpoint = `${data}/.update-before.db`, check = `${data}/.migration-check.db`;
  copyFileSync(live, checkpoint);
  copyFileSync(live, check);
  dashboard(image, 'migrate', check);
  if (!(FAKE_C_NEVER_SERVES && versionOf(image) === 'C')) dashboard(image, 'serve');
  if (dashboard(image, 'healthcheck')) {
    writeFileSync(state, `DASHBOARD_IMAGE=${image}\n`);
    return [0, 'Production update succeeded: unknown version'];
  }
  if (!FAKE_RESTORES_NOTHING) copyFileSync(checkpoint, live);
  dashboard(FAKE_ROLLBACK_STARTS_A ? digest('A') : previous, 'serve');
  writeFileSync(rejected, image);
  return [1, 'Production update to unknown version failed. Previous image unknown version is running. Pre-update database restored.\nUpdate failed: RuntimeError'];
}

// `wrangler d1 migrations apply`, then `wrangler dev`.
function wrangler(args, { cwd, env = process.env }) {
  if (!args[0].endsWith('wrangler.js')) throw new Error(`fake docker: unexpected script ${args[0]}`);
  log({ wrangler: args[1], args, cwd, variables: Object.keys(env), processEnvBindings: env.CLOUDFLARE_INCLUDE_PROCESS_ENV });
  return Object.assign(new EventEmitter(), { pid: 0, exitCode: FAKE_WORKER_EXITS ? 1 : null, kill: () => log({ stopped: true }) });
}

childProcess.execFileSync = (command, args, options = {}) => {
  if (command === process.execPath) return wrangler(args, options) && '';
  if (command === 'taskkill') return log({ stopped: true });
  if (command !== 'docker') throw new Error(`fake docker: unexpected command ${command}`);
  return docker([...args], options.env ?? process.env);
};
childProcess.spawn = (command, args, options) => {
  if (command === process.execPath) return wrangler(args, options);
  if (command !== 'docker') throw new Error(`fake docker: unexpected command ${command}`);
  const child = Object.assign(new EventEmitter(), { stdout: new EventEmitter(), stderr: new EventEmitter() });
  const [code, output] = driver([...args]);
  setImmediate(() => { child.stdout.emit('data', output); child.emit('exit', code); });
  return child;
};
// The host has only the bridge address the test names.
net.createServer = () => Object.assign(new EventEmitter(), {
  listen(port, address, ready) { setImmediate(() => address === FAKE_BRIDGE ? ready() : this.emit('error', new Error('EADDRNOTAVAIL'))); },
  close: (closed) => closed(),
});
globalThis.fetch = async (url, { headers }) => {
  log({ fetch: url, authorization: headers.Authorization });
  return { status: 200 };
};
syncBuiltinESMExports();
