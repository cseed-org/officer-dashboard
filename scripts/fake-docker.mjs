// Preloaded (node --import) by update-rehearsal.test.mjs: every `docker` call the rehearsal
// makes is answered and logged here, so the test never reaches a Docker daemon. Compose's
// project name is resolved as Compose does it: -p, then COMPOSE_PROJECT_NAME from the
// process, then from the env files, then the compose file's own `name`.
import childProcess from 'node:child_process';
import { EventEmitter } from 'node:events';
import { appendFileSync, existsSync, readFileSync, writeFileSync } from 'node:fs';
import { syncBuiltinESMExports } from 'node:module';
import { resolve } from 'node:path';
import { parse } from 'yaml';

const { FAKE_DOCKER_LOG, FAKE_FOREIGN_FROM_CONFIG, FAKE_FOREIGN_VOLUME, FAKE_DRIVER_FAILS } = process.env;
const log = (entry) => appendFileSync(FAKE_DOCKER_LOG, JSON.stringify(entry) + '\n');
const digest = (version) => `localhost:5003/dashboard@sha256:${version.toLowerCase().repeat(64)}`;
let configCalls = 0;
let updates = 0;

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
  return { config, name: flag ?? (values.COMPOSE_PROJECT_NAME || config.name) };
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
  log({ compose: args[0], project: resolved.name, args });
  if (args[0] === 'config') {
    configCalls++;
    return JSON.stringify(render(resolved));
  }
  if (args[0] === 'ps') return 'container-id';
  if (args.includes('BACKUP_REHEARSAL_MODE=probe')) return 'B\nPASS';
  return '';
}

function docker(args, env) {
  if (args[0] === 'compose') return compose(args.slice(1), env);
  log({ docker: args[0], args });
  if (args.includes('BACKUP_REHEARSAL_MODE=recipient')) return 'age1synthetic\nPASS';
  if (args[0] === 'image') return JSON.stringify([{ RepoDigests: [digest(args[2].split(':').at(-1))] }]);
  if (args[0] === 'inspect') {
    return JSON.stringify([{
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
  const { name } = project([resolve(work, 'compose.cloudflare.yml')], [resolve(work, '.env'), state], env);
  log({ compose: 'update', project: name, args });
  if (FAKE_DRIVER_FAILS) return [1, 'Update failed: CalledProcessError'];
  for (const [, module] of readFileSync(resolve(work, 'update.py'), 'utf8').matchAll(/^from (\w+) import/gm)) {
    const ours = existsSync(resolve(import.meta.dirname, `${module}.py`));
    if (ours && !existsSync(resolve(work, `${module}.py`))) return [1, `ModuleNotFoundError: No module named '${module}'`];
  }
  updates++;
  if (updates === 1) {
    writeFileSync(state, `DASHBOARD_IMAGE=${image}\n`);
    return [0, 'Production update succeeded: unknown version'];
  }
  if (updates === 2) {
    return [1, 'Production update to unknown version failed. Previous image unknown version is running. Pre-update database restored.\nUpdate failed: RuntimeError'];
  }
  return [0, ''];
}

childProcess.execFileSync = (command, args, options = {}) => {
  if (command !== 'docker') throw new Error(`fake docker: unexpected command ${command}`);
  return docker([...args], options.env ?? process.env);
};
childProcess.spawn = (command, args) => {
  if (command !== 'docker') throw new Error(`fake docker: unexpected command ${command}`);
  const child = Object.assign(new EventEmitter(), { stdout: new EventEmitter(), stderr: new EventEmitter() });
  const [code, output] = driver([...args]);
  setImmediate(() => { child.stdout.emit('data', output); child.emit('exit', code); });
  return child;
};
syncBuiltinESMExports();
