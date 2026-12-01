"""Real updater/restore functions with external failures injected; Linux host tests."""
import contextlib
import gzip
import importlib.machinery
import importlib.util
import os
from pathlib import Path
import sqlite3
import subprocess
import tempfile
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]


def load(name, path):
    loader = importlib.machinery.SourceFileLoader(name, str(path))
    module = importlib.util.module_from_spec(importlib.util.spec_from_loader(name, loader))
    loader.exec_module(module)
    return module


update = load('updater', ROOT / 'scripts/update')
backup = load('backup', ROOT / 'server/deploy/backup.py')
OLD = 'example/dashboard@sha256:' + 'a' * 64
NEW = 'example/dashboard@sha256:' + 'b' * 64


class UpdateTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(dir=os.environ.get('PANE_SCRATCH_DIR'))
        self.addCleanup(self.temp.cleanup)
        self.deploy = Path(self.temp.name)
        self.state = self.deploy / 'prod-image.env'
        self.state.write_text('DASHBOARD_IMAGE="' + OLD + '" # valid Compose pin\n')
        self.db = 'before'
        self.checkpoint = None
        self.calls = []
        self.failure = None
        self.rollback_failure = False

    def run_command(self, args, env=None):
        args = args[8:]  # docker compose and the three configuration options
        self.calls.append((args, env['DASHBOARD_IMAGE']))
        command = args[-1]
        if args[0] == 'stop' and self.failure == 'partial-stop':
            self.failure = None
            raise RuntimeError('dashboard stopped; backup stop failed')
        if args[0] == 'stop' and self.rollback_failure and self.db == 'migrated':
            raise RuntimeError('rollback stop failed')
        if command == 'backup' and args[0] == 'run':
            if self.failure == 'backup':
                self.failure = None
                raise RuntimeError('sink offline')
            return 'snapshot-id'
        if command == 'checkpoint':
            self.assertIsNone(self.checkpoint, 'original checkpoint overwritten')
            self.checkpoint = self.db
        if command == 'migrate' and self.failure == 'migrate':
            raise RuntimeError('candidate migration failed')
        if args == ['up', '-d', '--no-deps', 'backup'] and self.failure == 'sidecar':
            self.failure = None
            raise RuntimeError('backup service infrastructure failed')
        if args[0] == 'up' and env['DASHBOARD_IMAGE'] == NEW:
            self.db = 'migrated'
            if self.failure == 'startup':
                raise RuntimeError('candidate startup failed after migration')
        if command == 'rollback':
            self.db = self.checkpoint
        if command == 'cleanup':
            self.checkpoint = None
        return ''

    def poll(self):
        cwd = Path.cwd()
        try:
            with patch.object(update, 'run', self.run_command), patch.object(update, 'notify'), patch('sys.argv', ['update', '--deploy-dir', str(self.deploy), '--image', NEW]):
                update.main()
        finally:
            os.chdir(cwd)

    def test_poll_uses_pinned_repository_and_project_env_file(self):
        self.state.write_text('DASHBOARD_IMAGE=registry.example.org/club/dashboard@sha256:' + 'a' * 64 + '\n')
        self.deploy.joinpath('.env').write_text('COMPOSE_PROJECT_NAME=another-club\nTUNNEL_NET=10.250.90\n')
        def command(args, env=None):
            if args[:3] == ['docker', 'buildx', 'imagetools']:
                self.assertEqual(args[4], 'registry.example.org/club/dashboard:prod')
                return '{"digest":"sha256:' + 'b' * 64 + '"}'
            self.assertEqual(args[2:8], ['--env-file', str(self.deploy / '.env'), '--env-file', str(self.state), '-f', str(self.deploy / 'compose.cloudflare.yml')])
            return ''
        cwd = Path.cwd()
        try:
            with patch.object(update, 'run', command), patch.object(update, 'notify'), patch('sys.argv', ['update', '--deploy-dir', str(self.deploy)]):
                update.main()
        finally:
            os.chdir(cwd)
        self.assertEqual(update.dotenv(self.state)['DASHBOARD_IMAGE'], 'registry.example.org/club/dashboard@sha256:' + 'b' * 64)

    def test_two_polls_after_failed_rollback_preserve_checkpoint(self):
        self.failure = 'startup'
        self.rollback_failure = True
        with self.assertRaises(RuntimeError):
            self.poll()
        calls = len(self.calls)
        with self.assertRaisesRegex(RuntimeError, 'operator recovery'):
            self.poll()
        self.assertEqual(len(self.calls), calls)
        self.assertEqual(self.checkpoint, 'before')
        self.assertEqual(self.db, 'migrated')
        self.assertTrue((self.deploy / 'update-recovery-required.json').exists())
        self.assertEqual(update.dotenv(self.state)['DASHBOARD_IMAGE'], OLD)

    def test_poll_image_reference_forms(self):
        digest = '@sha256:' + 'a' * 64
        for pin, repository in [
            ('repo' + digest, 'repo'),
            ('repo:release' + digest, 'repo'),
            ('host:5000/club/repo' + digest, 'host:5000/club/repo'),
            ('host:5000/club/repo:release' + digest, 'host:5000/club/repo'),
        ]:
            with self.subTest(pin=pin):
                self.state.write_text('DASHBOARD_IMAGE=' + pin + '\n')
                def command(args, env=None):
                    if args[:3] == ['docker', 'buildx', 'imagetools']:
                        self.assertEqual(args[4], repository + ':prod')
                        return '{"digest":"sha256:' + 'b' * 64 + '"}'
                    return ''
                cwd = Path.cwd()
                try:
                    with patch.object(update, 'run', command), patch.object(update, 'notify'), patch('sys.argv', ['update', '--deploy-dir', str(self.deploy)]):
                        update.main()
                finally:
                    os.chdir(cwd)
                self.assertEqual(update.dotenv(self.state)['DASHBOARD_IMAGE'], repository + '@sha256:' + 'b' * 64)

    def test_poll_rejects_unpinned_or_missing_image_before_docker(self):
        for contents in ['DASHBOARD_IMAGE=repo:prod\n', '', 'DASHBOARD_IMAGE=\n']:
            with self.subTest(contents=contents):
                self.state.write_text(contents)
                cwd = Path.cwd()
                try:
                    with patch.object(update, 'run') as command, patch('sys.argv', ['update', '--deploy-dir', str(self.deploy)]):
                        with self.assertRaisesRegex(ValueError, 'previous image must be pinned by digest'):
                            update.main()
                        command.assert_not_called()
                finally:
                    os.chdir(cwd)

    def test_sink_outage_retries_same_image_automatically(self):
        self.failure = 'backup'
        with self.assertRaises(RuntimeError):
            self.poll()
        self.assertFalse((self.deploy / 'rejected-prod-image').exists())
        self.poll()
        self.assertEqual(update.dotenv(self.state)['DASHBOARD_IMAGE'], NEW)

    def test_sidecar_failure_does_not_reject_candidate(self):
        self.failure = 'sidecar'
        with self.assertRaises(RuntimeError):
            self.poll()
        self.assertEqual(self.db, 'before')
        self.assertFalse((self.deploy / 'rejected-prod-image').exists())
        self.poll()
        self.assertEqual(update.dotenv(self.state)['DASHBOARD_IMAGE'], NEW)

    def test_partial_stop_reconciles_previous_services(self):
        self.failure = 'partial-stop'
        with self.assertRaises(RuntimeError):
            self.poll()
        self.assertIn((['up', '-d', '--no-deps', 'dashboard', 'backup'], OLD), self.calls)
        self.assertFalse((self.deploy / 'update-recovery-required.json').exists())
        self.poll()
        self.assertEqual(update.dotenv(self.state)['DASHBOARD_IMAGE'], NEW)

    def test_candidate_failure_rejected_only_after_successful_recovery(self):
        self.failure = 'startup'
        with self.assertRaises(RuntimeError):
            self.poll()
        self.assertEqual(self.db, 'before')
        calls = len(self.calls)
        self.poll()
        self.assertEqual(len(self.calls), calls)
        self.assertEqual((self.deploy / 'rejected-prod-image').read_text().strip(), NEW)

    def test_update_creates_the_missing_managed_secrets_directory(self):
        # A checkout updated with git pull before `scripts/setup host --yes` ran: the
        # compose file binds secrets/app-managed, which does not exist yet.
        (self.deploy / 'compose.cloudflare.yml').write_text('        source: ./secrets/app-managed\n')
        (self.deploy / 'secrets' / 'app').mkdir(parents=True)
        (self.deploy / 'secrets' / 'app' / 'discord-client-secret').write_text('kept')
        owners = []
        with patch.object(update.os, 'chown', lambda path, uid, gid: owners.append((Path(path).name, uid, gid))):
            self.poll()
        managed = self.deploy / 'secrets' / 'app-managed'
        self.assertTrue(managed.is_dir())
        self.assertEqual(managed.stat().st_mode & 0o777, 0o700)
        self.assertEqual(owners, [('app-managed', 10001, 10001)])
        self.assertEqual((self.deploy / 'secrets' / 'app' / 'discord-client-secret').read_text(), 'kept')
        self.assertEqual(sorted(p.name for p in (self.deploy / 'secrets').iterdir()), ['app', 'app-managed'])
        # The directory exists before any service is touched.
        self.assertEqual(self.calls[0][0][0], 'pull')
        self.assertIn(NEW, self.state.read_text())

    def test_update_leaves_an_existing_managed_directory_and_older_compose_files_alone(self):
        (self.deploy / 'secrets' / 'app-managed').mkdir(parents=True)
        (self.deploy / 'secrets' / 'app-managed').chmod(0o750)
        (self.deploy / 'compose.cloudflare.yml').write_text('        source: ./secrets/app-managed\n')
        with patch.object(update.os, 'chown', side_effect=AssertionError('must not chown')):
            self.poll()
        self.assertEqual((self.deploy / 'secrets' / 'app-managed').stat().st_mode & 0o777, 0o750)
        other = Path(tempfile.mkdtemp(dir=self.temp.name))
        (other / 'secrets').mkdir()
        (other / 'compose.cloudflare.yml').write_text('        source: ./secrets/app\n')
        update.ensure_managed_dir(other)
        self.assertEqual([p.name for p in (other / 'secrets').iterdir()], [])

    def assert_refused_before_stopping(self, reason):
        (self.deploy / 'compose.cloudflare.yml').write_text('        source: ./secrets/app-managed\n')
        messages = []
        with patch.object(update, 'notify', lambda message, settings: messages.append(message)):
            with self.assertRaises(update.ManagedDirError) as raised:
                with patch.object(update, 'run', self.run_command), patch('sys.argv', ['update', '--deploy-dir', str(self.deploy), '--image', NEW]):
                    cwd = Path.cwd()
                    try:
                        update.main()
                    finally:
                        os.chdir(cwd)
        # Nothing was pulled, stopped or started, and the running image stays pinned.
        self.assertEqual(self.calls, [], reason)
        self.assertIn(OLD, self.state.read_text())
        self.assertFalse((self.deploy / 'update-recovery-required.json').exists())
        self.assertIn('scripts/setup host --yes', str(raised.exception))
        self.assertTrue(any('scripts/setup host --yes' in m for m in messages), messages)
        return str(raised.exception)

    def test_update_refuses_a_dangling_managed_directory_symlink(self):
        (self.deploy / 'secrets').mkdir()
        (self.deploy / 'secrets' / 'app-managed').symlink_to(self.deploy / 'secrets' / 'gone')
        self.assertIn('symbolic link', self.assert_refused_before_stopping('dangling symlink'))

    def test_update_refuses_a_symlink_to_the_read_only_secrets(self):
        (self.deploy / 'secrets' / 'app').mkdir(parents=True)
        (self.deploy / 'secrets' / 'app-managed').symlink_to('app')
        self.assertIn('symbolic link', self.assert_refused_before_stopping('symlink to secrets/app'))
        self.assertTrue((self.deploy / 'secrets' / 'app-managed').is_symlink(), 'the symlink was changed')

    def test_update_refuses_a_file_in_place_of_the_managed_directory(self):
        (self.deploy / 'secrets').mkdir()
        (self.deploy / 'secrets' / 'app-managed').write_text('not a directory')
        self.assert_refused_before_stopping('regular file')

    def test_update_stops_nothing_when_the_managed_directory_cannot_be_created(self):
        (self.deploy / 'secrets').mkdir()
        def denied(path, mode=0o777):
            raise PermissionError(13, 'Permission denied', str(path))
        with patch.object(update.os, 'mkdir', denied):
            self.assert_refused_before_stopping('mkdir denied')
        self.assertFalse((self.deploy / 'secrets' / 'app-managed').exists())

    def test_update_stops_nothing_without_a_secrets_directory(self):
        self.assert_refused_before_stopping('no secrets directory')

    def test_dotenv_quotes_comments_and_literal_hash(self):
        self.state.write_text('export DASHBOARD_IMAGE = "' + OLD + '" # pin\nA=foo#bar\nB=hello # note\nC=\'quoted value\'\n')
        self.assertEqual(update.dotenv(self.state), {'DASHBOARD_IMAGE': OLD, 'A': 'foo#bar', 'B': 'hello', 'C': 'quoted value'})


class RestoreTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(dir=os.environ.get('PANE_SCRATCH_DIR'))
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)

    def test_literal_sqlite_uri_characters(self):
        for name in ['percent%20', 'question?mode=memory#']:
            directory = self.root / name
            directory.mkdir()
            source, target = directory / 'source.db', directory / 'copy.db'
            with contextlib.closing(sqlite3.connect(source)) as db, db:
                db.execute('CREATE TABLE proof(value)')
                db.execute("INSERT INTO proof VALUES('present')")
            backup.copy_database(source, target)
            with contextlib.closing(sqlite3.connect(target)) as db:
                self.assertEqual(db.execute('SELECT value FROM proof').fetchone(), ('present',))
            target.write_bytes(b'not sqlite')
            with self.assertRaises(sqlite3.DatabaseError):
                backup.integrity(target)

    def test_restore_input_decrypts_gunzips_and_places(self):
        source_db = self.root / 'source.db'
        with contextlib.closing(sqlite3.connect(source_db)) as db, db:
            db.execute('CREATE TABLE proof(value)')
            db.execute("INSERT INTO proof VALUES('present')")
        ciphertext = self.root / 'dashboard-2026-11-20.db.gz.age'
        ciphertext.write_bytes(b'drive ciphertext')
        target = self.root / 'restored.db'
        def decrypt(args, **kwargs):
            with gzip.open(args[args.index('-o') + 1], 'wb') as output:
                output.write(source_db.read_bytes())
        with patch.object(backup.subprocess, 'run', decrypt):
            backup.restore_local(ciphertext, target, 'offline-identity')
        with contextlib.closing(sqlite3.connect(target)) as db:
            self.assertEqual(db.execute('SELECT value FROM proof').fetchone(), ('present',))
        with self.assertRaises(ValueError):
            backup.restore_local(ciphertext, target, 'offline-identity')
        with self.assertRaises(ValueError):
            backup.restore_local(ciphertext, self.root / 'other.db', '')
        self.assertFalse((self.root / 'other.db').exists())

    def test_restore_input_falls_back_to_copy_across_filesystems(self):
        source_db = self.root / 'source.db'
        with contextlib.closing(sqlite3.connect(source_db)) as db, db:
            db.execute('CREATE TABLE proof(value)')
            db.execute("INSERT INTO proof VALUES('present')")
        ciphertext = self.root / 'dashboard-2026-11-20.db.gz.age'
        ciphertext.write_bytes(b'drive ciphertext')
        target = self.root / 'restored.db'
        def decrypt(args, **kwargs):
            with gzip.open(args[args.index('-o') + 1], 'wb') as output:
                output.write(source_db.read_bytes())
        real_link = os.link
        def exdev(src, dst):
            if str(dst).endswith('snapshot.age'):
                raise OSError(18, 'Invalid cross-device link')
            return real_link(src, dst)
        with patch.object(backup.os, 'link', exdev), patch.object(backup.subprocess, 'run', decrypt):
            backup.restore_local(ciphertext, target, 'offline-identity')
        with contextlib.closing(sqlite3.connect(target)) as db:
            self.assertEqual(db.execute('SELECT value FROM proof').fetchone(), ('present',))

    def test_restore_never_replaces_competing_destination(self):
        for encrypted_only in [True, False]:
            target = self.root / str(encrypted_only)
            class Sink:
                def list(inner):
                    return [{'id': 'test', 'kind': 'hourly'}]
                def download(inner, snapshot, path):
                    path.write_bytes(b'ciphertext')
                    target.write_bytes(b'competing output')
            def decrypt(args, **kwargs):
                source = self.root / 'db'
                with contextlib.closing(sqlite3.connect(source)) as db, db:
                    db.execute('CREATE TABLE proof(value)')
                with gzip.open(args[args.index('-o') + 1], 'wb') as output:
                    output.write(source.read_bytes())
            with patch.object(backup, 'Sink', Sink), patch.object(backup.subprocess, 'run', decrypt):
                with self.assertRaises(FileExistsError):
                    backup.restore('latest', target, 'offline-identity', encrypted_only)
            self.assertEqual(target.read_bytes(), b'competing output')


if __name__ == '__main__':
    unittest.main()
