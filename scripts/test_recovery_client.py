"""Recovery workstation checks, including platforms without fcntl."""
import ast
import contextlib
import gzip
from http.server import BaseHTTPRequestHandler, HTTPServer
import importlib.util
import io
import os
from pathlib import Path
import sqlite3
import subprocess
import sys
import tempfile
import threading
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

    def test_client_parses_on_python_3_7(self):
        # The runbooks ask a recovery workstation only for Python 3, so it may be an old one.
        ast.parse(BACKUP.read_text(encoding='utf8'), feature_version=(3, 7))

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

    def test_failed_restore_says_why(self):
        (self.root / 'taken.db').write_bytes(b'')
        saved = ('restore', '--input', 'saved.age')
        for args, reason in [
            ((*saved, '--identity', 'id.key', '--output', 'taken.db'), 'destination already exists'),
            ((*saved, '--output', 'new.db'), 'needs the off-box age identity'),
            ((*saved, '--identity', 'id.key'), 'restore needs --output'),
            (('restore', '--input', 'gone.age', '--identity', 'id.key', '--output', 'new.db'),
             'Reason: input file not found: gone.age'),
            (('download', '--input', 'saved.age', '--output', 'new.age'), '--input belongs to restore'),
            (('restore', '--identity', 'id.key', '--output', 'new.db'), 'BACKUP_SINK_URL is not set'),
        ]:
            with self.subTest(reason=reason):
                result = self.run_client(*args)
                self.assertEqual(result.returncode, 1)
                self.assertIn('Backup operation failed: ', result.stderr)
                self.assertIn(reason, result.stderr)

    def test_failed_restore_keeps_addresses_and_credentials_out(self):
        class Refuse(BaseHTTPRequestHandler):
            def do_GET(self):
                self.send_error(403, 'private-detail')

            def log_message(self, *args):
                pass
        server = HTTPServer(('127.0.0.1', 0), Refuse)
        self.addCleanup(server.server_close)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.shutdown)
        url = f'http://127.0.0.1:{server.server_port}/private-path'
        # http.client refuses the second bearer and quotes it in its error.
        for bearer, reason in [('private-bearer', 'HTTP 403'), ('private\nbearer', 'ValueError')]:
            with self.subTest(reason=reason):
                result = self.run_client('download', '--output', 'new.age', BACKUP_SINK_URL=url, BACKUP_BEARER_SECRET=bearer)
                self.assertEqual(result.returncode, 1)
                self.assertIn(reason, result.stderr)
                self.assertNotIn('private', result.stderr)

    def test_reason_stays_out_of_discord(self):
        backup = load_backup()
        stderr = io.StringIO()
        with patch.object(backup, 'alert') as alert, contextlib.redirect_stderr(stderr):
            backup.report_failure(FileNotFoundError(2, 'No such file', '/home/someone/saved.age'))
        alert.assert_called_once_with('Backup operation failed: FileNotFoundError')
        self.assertIn('/home/someone/saved.age', stderr.getvalue())
