"""Recovery workstation checks, including platforms without fcntl."""
import contextlib
import gzip
import importlib.util
import io
import os
from pathlib import Path
import sqlite3
import subprocess
import sys
import tempfile
import types
import unittest
from unittest.mock import patch


BACKUP = Path(__file__).resolve().parents[1] / 'server/deploy/backup.py'


def load_backup():
    spec = importlib.util.spec_from_file_location('recovery_backup', BACKUP)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class RecoveryClientTests(unittest.TestCase):
    def test_import_and_dispatch_restore_without_fcntl(self):
        with patch.dict(sys.modules, {'fcntl': None}):
            backup = load_backup()
            for command in ('restore', 'download'):
                with self.subTest(command=command), patch.object(backup, 'restore') as restore:
                    with patch('sys.argv', ['backup.py', command, '--output', 'new-file']):
                        backup.main()
                    restore.assert_called_once_with('latest', 'new-file', None, command == 'download')

    def test_user_agent_applies_to_json_and_raw_sink_requests(self):
        backup = load_backup()
        with patch.dict(backup.os.environ, {'BACKUP_SINK_URL': 'https://example.test'}), patch.object(backup, 'setting', return_value='test'):
            sink = backup.Sink()
        with patch.object(backup.urllib.request, 'build_opener') as opener:
            for method, data, raw, body in [('GET', None, False, b'[]'), ('POST', {}, False, b'{}'), ('PUT', b'chunk', True, b'chunk')]:
                with self.subTest(method=method):
                    send = opener.return_value.open
                    send.return_value = io.BytesIO(body)
                    sink.request('/test', method, data, raw)
                    self.assertEqual(send.call_args.args[0].get_header('User-agent'), 'dashboard-backup')


class RecoveryCommandTests(unittest.TestCase):
    """Runs backup.py as the runbooks do, on a machine that never held the dashboard."""
    def setUp(self):
        temp = tempfile.TemporaryDirectory(dir=os.environ.get('PANE_SCRATCH_DIR'))
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        (self.root / 'saved.age').write_bytes(b'ciphertext')

    def run_client(self, *args, **env):
        clean = {key: value for key, value in os.environ.items()
                 if key not in ('DB_PATH', 'DISCORD_WEBHOOK_URL') and not key.startswith('BACKUP_')}
        return subprocess.run([sys.executable, str(BACKUP), *args], cwd=self.root, env=clean | env,
                              capture_output=True, text=True, timeout=60)

    @unittest.skipIf(os.name == 'nt', 'the stand-in age is a shell script')
    def test_documented_offline_restore_needs_no_data_folder(self):
        with contextlib.closing(sqlite3.connect(self.root / 'source.db')) as db, db:
            db.execute('CREATE TABLE proof(value)')
            db.execute("INSERT INTO proof VALUES('present')")
        (self.root / 'saved.age').write_bytes(gzip.compress((self.root / 'source.db').read_bytes()))
        tools = self.root / 'bin'
        tools.mkdir()
        (tools / 'age').write_text('#!/bin/sh\n# age -d -i <identity> -o <output> <input>\nexec cp "$6" "$5"\n')
        (tools / 'age').chmod(0o755)
        path = f"{tools}{os.pathsep}{os.environ['PATH']}"
        missing = str(self.root / 'no-such-folder' / 'dashboard.db')
        for name, env in [('unset.db', {}), ('missing.db', {'DB_PATH': missing})]:
            with self.subTest(output=name):
                result = self.run_client('restore', '--input', 'saved.age', '--identity', 'id.key', '--output', name,
                                         PATH=path, **env)
                self.assertEqual((result.returncode, result.stderr), (0, ''))
                with contextlib.closing(sqlite3.connect(self.root / name)) as db:
                    self.assertEqual(db.execute('SELECT value FROM proof').fetchone(), ('present',))

    def test_only_the_writers_take_the_lock(self):
        backup = load_backup()
        locked = []
        fcntl = types.SimpleNamespace(LOCK_EX=2, flock=lambda handle, how: locked.append(how))
        for command, writes in [('restore', 0), ('download', 0), ('backup', 1), ('membership', 1)]:
            locked.clear()
            folder = self.root if writes else self.root / 'no-such-folder'
            with self.subTest(command=command), patch.dict(sys.modules, {'fcntl': fcntl}), \
                    patch.dict(os.environ, {'DB_PATH': str(folder / 'dashboard.db')}), \
                    patch.object(backup, 'restore'), patch.object(backup, 'backup'), patch.object(backup, 'membership'), \
                    patch('sys.argv', ['backup.py', command, '--output', 'new-file']):
                backup.main()
                self.assertEqual(len(locked), writes)
