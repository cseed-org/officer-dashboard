// Isolated local registry/compose rehearsal: A -> B succeeds; unhealthy C restores B/data.
// How to run it: docs/deploy/upgrade-existing.md, "Rehearse an update".
import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { randomBytes, randomUUID } from 'node:crypto';
import { copyFileSync, cpSync, mkdirSync, mkdtempSync, openSync, rmSync, writeFileSync, readFileSync } from 'node:fs';
import { createServer } from 'node:net';
import { resolve } from 'node:path';
const root=resolve(import.meta.dirname,'..');
const scratch=process.env.PANE_SCRATCH_DIR || resolve(root,'.pane/scratch');
mkdirSync(scratch,{recursive:true});
const work=mkdtempSync(resolve(scratch,'update-rehearsal-'));
const id='p3-rehearsal-'+Date.now();
const composeSource=readFileSync(resolve(root,'server/deploy/compose.cloudflare.yml'),'utf8').replaceAll('\r\n','\n');
// Inherited variables win over the env files: drop every one the compose file reads, and Compose's
// own settings, so that only this run's files decide the project, the image and the network.
const composeInputs=new Set([...composeSource.matchAll(/\$\{(\w+)/g)].map(([,name])=>name));
const env=Object.fromEntries(Object.entries(process.env).filter(([name])=>!composeInputs.has(name.toUpperCase()) && !/^COMPOSE_/i.test(name)));
env.COMPOSE_PROJECT_NAME=id;
const docker=(...args)=>execFileSync('docker',args,{encoding:'utf8',env,stdio:['ignore','pipe','pipe']}).trim();
const save=(name,body)=>writeFileSync(resolve(work,name),body);
const registry=id+'-registry';
const compose=(...args)=>docker('compose','-p',id,'--env-file',resolve(work,'.env'),'--env-file',resolve(work,'prod-image.env'),'-f',resolve(work,'compose.cloudflare.yml'),...args);
// What Compose itself resolves, not what this script meant to write. Throws unless the project,
// and every volume and network it would create or remove, is this run's own.
const verifiedConfig=()=>{
 const rendered=JSON.parse(compose('config','--format','json'));
 assert.equal(rendered.name,id,'Compose resolved a project that is not this rehearsal');
 for(const {name} of [...Object.values(rendered.volumes),...Object.values(rendered.networks)]) {
  assert.ok(name.startsWith(id),`${name} does not belong to this rehearsal`);
 }
 return rendered;
};
// What Node and Wrangler need to run. The Worker must see nothing else from this shell: Wrangler
// can be told to bind the whole environment, and an exported webhook would then get its alerts.
const workerEnv={CLOUDFLARE_INCLUDE_PROCESS_ENV:'false'};
for(const name of ['PATH','HOME','TMPDIR','SystemRoot','USERPROFILE','APPDATA','LOCALAPPDATA','TEMP','TMP']) {
 if(process.env[name]!==undefined) workerEnv[name]=process.env[name];
}
const bearer=randomBytes(32).toString('hex');
let worker;
// Local Wrangler, run from a copy of the Worker with its own new D1 state: the checkout's
// .dev.vars (a real webhook, perhaps) and local D1 data are never used.
const startWorker=async()=>{
 const source=resolve(root,'server/deploy/backup-sink'), sink=resolve(work,'backup-sink'), log=resolve(work,'wrangler.log');
 const wrangler=resolve(source,'node_modules/wrangler/bin/wrangler.js');
 for(const name of ['wrangler.toml','migrations','src']) cpSync(resolve(source,name),resolve(sink,name),{recursive:true});
 const state=['--local','--persist-to',resolve(work,'d1')];
 execFileSync(process.execPath,[wrangler,'d1','migrations','apply','BACKUPS',...state],{cwd:sink,env:workerEnv,stdio:'pipe'});
 // Listen only where containers reach this host: the Docker bridge address when the host has
 // it, else loopback, which Docker Desktop forwards to. Bind to find out: os.networkInterfaces()
 // leaves the bridge out until a container runs on it.
 const hosts=docker('run','--rm','--add-host','host.docker.internal:host-gateway','--entrypoint','cat','dashboard-backup-qa','/etc/hosts');
 const gateway=/^([\d.]+)\s+host\.docker\.internal/m.exec(hosts)?.[1];
 const bindable=Boolean(gateway) && await new Promise(done=>{
  const probe=createServer().once('error',()=>done(false));
  probe.listen(0,gateway,()=>probe.close(()=>done(true)));
 });
 const address=bindable?gateway:'127.0.0.1';
 worker=spawn(process.execPath,[wrangler,'dev',...state,'--ip',address,'--port','8791','--var',`BACKUP_BEARER_SECRET:${bearer}`],{cwd:sink,env:workerEnv,stdio:['ignore',openSync(log,'w'),'ignore']});
 // Only this run's Worker accepts this bearer, so another one on the port is not taken for it.
 for(let n=0;n<120 && worker.exitCode===null;n++) {
  try { if((await fetch(`http://${address}:8791/snapshots`,{headers:{Authorization:`Bearer ${bearer}`}})).status===200) return; } catch {}
  await new Promise(done=>setTimeout(done,500));
 }
 throw new Error(`The backup Worker did not become ready on ${address}:8791. Wrangler's log:\n${readFileSync(log,'utf8')}`);
};
const stopWorker=()=>{
 if(!worker || worker.exitCode!==null) return;
 if(process.platform!=='win32') worker.kill('SIGTERM');
 else try { execFileSync('taskkill',['/pid',String(worker.pid),'/T','/F'],{stdio:'ignore'}); } catch {}
};
let started=false, isolated=false, passed=false;
const built=[];
try {
 await startWorker();
 docker('run','-d','--name',registry,'-p','127.0.0.1:5003:5000','registry:3@sha256:82f6ff4a7f982960c8aa51617fea3aabc485df6e55cce80d22deb1de36f1bc3c');
 started=true;
 const recipient=docker('run','--rm','--entrypoint','/app/backup-test','-e','BACKUP_REHEARSAL_MODE=recipient','dashboard-backup-test','-test.run=^TestRehearsalHelper$').split('\n')[0];

 const images={};
 // A stands in for 1.0.0, whose image has no label for a safe checkpoint tool: A -> B must use
 // B's tool for the checkpoint, and B -> C the installed B's.
 for(const version of ['A','B','C']) {
  // B writes its version only over A's: restarted after C it must leave the data as it finds
  // it, or a rollback that restored nothing would look like one that worked.
  save('dashboard-wrapper',`#!/bin/sh
set -eu
if [ "$1" = healthcheck ] && [ "${version}" = C ]; then exit 1; fi
if [ "$1" = serve ] || [ "$1" = migrate ]; then
  /app/dashboard-real migrate
  if [ "${version}" = C ] || [ "$(BACKUP_REHEARSAL_MODE=probe /app/backup-test -test.run=^TestRehearsalHelper$ | head -n 1)" = A ]; then
    BACKUP_REHEARSAL_MODE=set BACKUP_REHEARSAL_VERSION=${version} /app/backup-test -test.run=^TestRehearsalHelper$
  fi
  if [ "${version}" = C ] && [ "$1" = serve ]; then : > /data/rehearsal-c-served; fi
fi
exec /app/dashboard-real "$@"
`);
  save('Dockerfile',`FROM dashboard-backup-qa
USER root
RUN cp /app/dashboard /app/dashboard-real
COPY dashboard-wrapper /app/dashboard
COPY --from=dashboard-backup-test /app/backup-test /app/backup-test
RUN chmod 755 /app/dashboard
USER dashboard
LABEL rehearsal="${version}"
${version==='A'?'LABEL officerdashboard.checkpoint=""\n':''}`);
  const tag=`localhost:5003/dashboard:${version}`;
  built.push(tag);
  docker('build','-t',tag,work);
  docker('push',tag);
  const [image]=JSON.parse(docker('image','inspect',tag));
  assert.equal(image.Config.Labels['officerdashboard.checkpoint'],version==='A'?'':'1');
  images[version]=image.RepoDigests.find(s=>s.startsWith('localhost:5003/dashboard@'));
 }
 save('Dockerfile.driver','FROM docker:27-cli@sha256:851f91d241214e7c6db86513b270d58776379aacc5eb9c4a87e5b47115e3065c\nRUN apk add --no-cache python3\n');
 built.push(id+'-driver');
 docker('build','-f',resolve(work,'Dockerfile.driver'),'-t',id+'-driver',work);
 save('.env','');
 save('prod-image.env','DASHBOARD_IMAGE='+images.A+'\n');
 save('dashboard.env',`DISCORD_CLIENT_SECRET_FILE=/run/secrets/app/discord-client-secret
`);
 save('backup.env',`BACKUP_SINK_URL=http://host.docker.internal:8791
BACKUP_BEARER_SECRET_FILE=/run/secrets/backup/bearer
BACKUP_AGE_RECIPIENT=${recipient}
`);
 const appSecrets=id+'-app-secrets', backupSecrets=id+'-backup-secrets';
 for(const [volume,name,value] of [[appSecrets,'discord-client-secret','synthetic-app-secret'],[backupSecrets,'bearer',bearer]]) {
  docker('volume','create',volume);
  docker('run','--rm','--user','0','--entrypoint','sh','-v',`${volume}:/secret`, 'dashboard-backup-qa','-c',`printf '%s' '${value}' > /secret/${name}; chown 10001:10001 /secret/${name}; chmod 400 /secret/${name}`);
 }
 let config=composeSource;
 const edit=(from,to)=>{
  const edited=config.replaceAll(from,to);
  assert.notEqual(edited,config,`compose.cloudflare.yml no longer contains ${from}`);
  config=edited;
 };
 edit(/^name: .*$/gm,`name: ${id}`);
 // Before ./secrets/app, whose pattern would also match it. A new volume is owned by root, so
 // the rehearsed dashboard runs with a managed directory it cannot write, as an install does
 // before \`scripts/setup host\` has run.
 edit(/type: bind\n        source: \.\/secrets\/app-managed/g,'type: volume\n        source: app-managed');
 edit(/type: bind\n        source: \.\/secrets\/app/g,'type: volume\n        source: app-secrets');
 edit(/type: bind\n        source: \.\/secrets\/backup/g,'type: volume\n        source: backup-secrets');
 edit('        bind: {create_host_path: false}\n','');
 edit('    env_file: dashboard.env','    extra_hosts: ["host.docker.internal:host-gateway"]\n    env_file: dashboard.env');
 edit('    env_file: backup.env','    extra_hosts: ["host.docker.internal:host-gateway"]\n    env_file: backup.env');
 config+=`  app-secrets:
    external: true
    name: ${appSecrets}
  backup-secrets:
    external: true
    name: ${backupSecrets}
  app-managed: {}
`;
 save('compose.cloudflare.yml',config);
 save('.env',`APP_URL=https://rehearsal.example.org
TUNNEL_TOKEN_FILE=/not-used-in-local-test
TUNNEL_NET=10.251.243
COMPOSE_PROJECT_NAME=${id}
`);
 copyFileSync(resolve(root,'scripts/update'),resolve(work,'update.py'));
 copyFileSync(resolve(root,'scripts/hostlib.py'),resolve(work,'hostlib.py'));
 const rendered=verifiedConfig();
 isolated=true;
 compose('run','--rm','--no-deps','-e','BACKUP_REHEARSAL_MODE=prepare','-e','BACKUP_REHEARSAL_VERSION=A','--entrypoint','/app/backup-test','dashboard','-test.run=^TestRehearsalHelper$');
 for(const name of ['dashboard','backup','cloudflared']) {
  assert.equal(rendered.services[name].read_only,true);
  assert.ok(rendered.services[name].cap_drop.includes('ALL'));
  assert.ok(rendered.services[name].mem_limit>0 && rendered.services[name].pids_limit>0);
 }
 assert.ok(!('TUNNEL_TOKEN' in rendered.services.cloudflared.environment));
 assert.equal(rendered.services.cloudflared.environment.TUNNEL_TOKEN_FILE,'/run/secrets/tunnel-token');
 compose('up','-d','--no-deps','dashboard');
 const update=(image)=>new Promise(resolveResult=>{
  const child=spawn('docker',['run','--rm','-e',`COMPOSE_PROJECT_NAME=${id}`,'-v','/var/run/docker.sock:/var/run/docker.sock','-v',`${work}:/rehearsal`,id+'-driver','python3','/rehearsal/update.py','--deploy-dir','/rehearsal','--image',image],{stdio:['ignore','pipe','pipe']});
  let output=''; child.stdout.on('data',v=>output+=v); child.stderr.on('data',v=>output+=v);
  child.on('exit',code=>resolveResult({code,output}));
 });
 let result=await update(images.B);
 assert.equal(result.code,0,result.output);
 assert.match(readFileSync(resolve(work,'prod-image.env'),'utf8'),new RegExp(images.B.split('@')[1]));
 const probe=()=>compose('exec','-T','-e','BACKUP_REHEARSAL_MODE=probe','dashboard','/app/backup-test','-test.run=^TestRehearsalHelper$').split('\n')[0];
 assert.equal(probe(),'B');
 // Every checkpoint file of a finished update is gone, also after a rollback.
 const assertNoCheckpoint=()=>assert.equal(compose('exec','-T','dashboard','sh','-c','ls -A /data | grep -E "^[.](update-before|migration-check)" || true'),'');
 assertNoCheckpoint();
 const running=()=>JSON.parse(docker('inspect',compose('ps','-q','dashboard')))[0];
 const inspect=running();
 assert.equal(inspect.HostConfig.ReadonlyRootfs,true);
 assert.ok(inspect.HostConfig.CapDrop.includes('ALL'));
 assert.equal(inspect.HostConfig.Memory,512*1024*1024);
 assert.equal(inspect.HostConfig.PidsLimit,128);
 assert.ok(!inspect.Config.Env.some(value=>value.startsWith('BACKUP_BEARER_SECRET')));
 compose('exec','-T','dashboard','sh','-c','test ! -e /run/secrets/backup && test ! -w /app && test -w /data && test -w /tmp');
 const marker='B-'+randomUUID();
 compose('exec','-T','-e','BACKUP_REHEARSAL_MODE=set','-e',`BACKUP_REHEARSAL_VERSION=${marker}`,'dashboard','/app/backup-test','-test.run=^TestRehearsalHelper$');
 assert.equal(probe(),marker);
 console.log('A -> B: healthy, data B, digest persisted; hardening and secret isolation verified');
 result=await update(images.C);
 assert.equal(result.code,1,result.output);
 assert.match(result.output,/Previous image .+ is running\. Pre-update database restored\./);
 compose('exec','-T','dashboard','test','-f','/data/rehearsal-c-served'); // C did overwrite the live data
 assert.equal(probe(),marker,'the rollback did not restore the data from before C');
 assert.equal(running().Image,inspect.Image,'the rollback did not start image B again');
 assert.match(readFileSync(resolve(work,'prod-image.env'),'utf8'),new RegExp(images.B.split('@')[1]));
 assertNoCheckpoint();
 console.log('broken C -> B: automatic rollback, image B running, pre-update data and digest intact');
 result=await update(images.C);
 assert.equal(result.code,0,result.output);
 assert.equal(probe(),marker);
 console.log('rejected C is skipped on subsequent polls');
 passed=true;
} finally {
 stopWorker();
 if(started) {
  // Until the project was verified nothing was started in it, so there is nothing to remove.
  if(isolated) {
   try { verifiedConfig(); compose('down','-v'); }
   catch(error) {
    console.error(`Teardown of ${id} did not finish; its containers and volumes may remain: ${error.message}`);
    process.exitCode=1;
   }
  }
  docker('rm','-f',registry);
  for(const name of [id+'-app-secrets',id+'-backup-secrets']) {try {docker('volume','rm',name);} catch {}}
 }
 if(passed && !process.exitCode) {
  try { docker('image','rm',...built); rmSync(work,{recursive:true,force:true,maxRetries:10}); }
  catch(error) { console.error(`Could not remove ${built.join(', ')} or ${work}: ${error.message}`); }
 } else console.error(`Kept to find the cause: ${work}${built.length?` and the images ${built.join(', ')}`:''}`);
}
