"""Recovery workstation checks, including platforms without fcntl."""
import importlib.util
import io
from pathlib import Path
import sys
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
