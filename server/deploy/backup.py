#!/usr/bin/env python3
"""Off-box restore client for the encrypted D1 snapshots that dashboard-backup makes."""
import argparse
from contextlib import closing
import gzip
import hashlib
import json
import os
from pathlib import Path
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import urllib.error
import urllib.request

CHUNK = 1_900_000
ORIGIN = ('This proves that the snapshot is intact, not who made it: anyone who knows the public age recipient can make '
          'a valid one. Before you use it, check its date and ID, and who the owners in it are.')


class RestoreError(ValueError):
    """A failure whose message is safe to print: it never holds a URL or a credential."""


def setting(key):
    direct, path = os.environ.get(key), os.environ.get(key + '_FILE')
    if not path:
        return direct or ''
    if direct:
        raise RestoreError('set a credential or its _FILE, not both')
    with open(path, encoding='utf8') as source:
        value = source.read(262145)
    if not value.strip() or len(value) > 262144:
        raise RestoreError('empty or oversized secret file')
    return value.strip()


def alert(message):
    print(message, file=sys.stderr)
    if os.environ.get('DISCORD_WEBHOOK_URL'):
        try:
            req = urllib.request.Request(os.environ['DISCORD_WEBHOOK_URL'], json.dumps({'content': message}).encode(),
                                         {'Content-Type': 'application/json', 'User-Agent': 'dashboard-backup'})
            urllib.request.urlopen(req, timeout=20).close()
        except Exception:
            print('Discord notification failed', file=sys.stderr)


class Sink:
    def __init__(self):
        if not os.environ.get('BACKUP_SINK_URL'):
            raise RestoreError('BACKUP_SINK_URL is not set')
        self.url = os.environ['BACKUP_SINK_URL'].rstrip('/')
        if not self.url.startswith(('https://', 'http://127.0.0.1:', 'http://localhost:', 'http://host.docker.internal:')):
            raise RestoreError('sink requires HTTPS')
        self.headers = {'User-Agent': 'dashboard-backup',
                        'Authorization': 'Bearer ' + setting('BACKUP_BEARER_SECRET'),
                       'CF-Access-Client-Id': setting('BACKUP_ACCESS_CLIENT_ID'),
                       'CF-Access-Client-Secret': setting('BACKUP_ACCESS_CLIENT_SECRET')}

    def request(self, path, raw=False):
        class NoRedirect(urllib.request.HTTPRedirectHandler):
            def redirect_request(self, *args):
                return None
        req = urllib.request.Request(self.url + path, headers=self.headers)
        with urllib.request.build_opener(NoRedirect).open(req, timeout=120) as response:
            body = response.read(CHUNK + 10000 if raw else 100000)
            return body if raw else json.loads(body)

    def list(self):
        return self.request('/snapshots')

    def download(self, snapshot, target):
        digest, total = hashlib.sha256(), 0
        with target.open('xb') as output:
            for n in range(snapshot['chunks']):
                data = self.request(f"/snapshots/{snapshot['id']}/chunks/{n}", raw=True)
                digest.update(data)
                total += len(data)
                output.write(data)
        if total != snapshot['size'] or digest.hexdigest() != snapshot['sha256']:
            target.unlink()
            raise RestoreError('ciphertext sha256/size mismatch')


def integrity(path):
    with closing(sqlite3.connect(Path(path).resolve().as_uri() + '?mode=ro', uri=True)) as db:
        if db.execute('PRAGMA integrity_check').fetchall() != [('ok',)]:
            raise RestoreError('SQLite integrity check failed')


def destination(command, target):
    if not target:
        raise RestoreError(command + ' needs --output')
    target = Path(target).resolve()
    if target.exists():
        raise RestoreError('destination already exists')
    return target


def place(ciphertext, target, identity):
    """Decrypt, gunzip and check beside the staged ciphertext, then link into place."""
    if not identity:
        raise RestoreError('restore needs the off-box age identity')
    compressed, database = ciphertext.with_suffix('.gz'), ciphertext.with_suffix('.db')
    subprocess.run(['age', '-d', '-i', identity, '-o', str(compressed), str(ciphertext)], check=True)
    with gzip.open(compressed, 'rb') as src, database.open('wb') as dst:
        shutil.copyfileobj(src, dst)
    integrity(database)
    os.link(database, target)


def restore(snapshot_id, target, identity, encrypted_only=False):
    target = destination('download' if encrypted_only else 'restore', target)
    sink = Sink()
    def matches(s):
        if s['kind'] == 'd1-weekly':  # SQL, not a database: only downloaded, and only when named
            return encrypted_only and snapshot_id in (s['id'], 'd1-weekly')
        return snapshot_id in (s['id'], 'latest')
    snapshots = [s for s in sink.list() if matches(s)]
    if not snapshots:
        raise RestoreError('no committed snapshot matches; a membership export can only be downloaded')
    with tempfile.TemporaryDirectory(prefix='restore-', dir=target.parent) as work:
        staged = Path(work) / 'snapshot.age'
        sink.download(snapshots[0], staged)
        if encrypted_only:
            os.link(staged, target)
        else:
            place(staged, target, identity)
    print('sha256 verified' + ('' if encrypted_only else '; integrity ok'))
    print('Snapshot {id} ({kind}), created {created_at}, sha256 {sha256}'.format(**snapshots[0]))
    print(ORIGIN)


def restore_local(source, target, identity):
    """Offline restore from a ciphertext file on hand: a drive-backup download, or a file
    saved from the Drive web UI."""
    source, target = Path(source), destination('restore', target)
    if not source.exists():
        raise RestoreError(f'input file not found: {source}')
    with tempfile.TemporaryDirectory(prefix='restore-', dir=target.parent) as work:
        staged = Path(work) / 'snapshot.age'
        try:
            os.link(source, staged)
        except OSError:
            # EXDEV: --input sits on a different filesystem (e.g. a browser download).
            shutil.copy2(source, staged)
        place(staged, target, identity)
    print('decrypted; integrity ok')
    print(ORIGIN)


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser()
    parser.add_argument('command', choices=['restore', 'download'])
    parser.add_argument('--snapshot', default='latest')
    parser.add_argument('--output')
    parser.add_argument('--identity')
    parser.add_argument('--input', help='restore from a local ciphertext file (e.g. a Drive download) instead of the sink')
    args = parser.parse_args()
    if args.input:
        if args.command != 'restore':
            raise RestoreError('--input belongs to restore')
        restore_local(args.input, args.output, args.identity)
    else:
        restore(args.snapshot, args.output, args.identity, args.command == 'download')


def failure_reason(error):
    # Network errors and other ValueErrors can quote the sink URL or a credential.
    if isinstance(error, urllib.error.HTTPError):
        return f'the backup sink answered HTTP {error.code}'
    if isinstance(error, urllib.error.URLError):
        return 'the backup sink could not be reached'
    if isinstance(error, subprocess.CalledProcessError):
        return f'age stopped with exit status {error.returncode}'
    if isinstance(error, (RestoreError, OSError, sqlite3.Error)):
        return str(error)
    return ''


def report_failure(error):
    alert('Backup operation failed: ' + type(error).__name__)
    # Only here, not in the alert: the reason can name local files, and the alert also goes to Discord.
    reason = failure_reason(error)
    if reason:
        print('Reason: ' + reason, file=sys.stderr)


if __name__ == '__main__':
    try:
        main()
    except Exception as error:
        report_failure(error)
        sys.exit(1)
