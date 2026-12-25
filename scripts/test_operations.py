"""Real updater/restore functions with external failures injected; Linux host tests."""
import contextlib
import gzip
import json
import importlib.machinery
import importlib.util
import io
import itertools
import os
from pathlib import Path
import re
import signal
import sqlite3
import subprocess
import sys
import tempfile
import textwrap
import threading
import time
import types
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]


def load(name, path):
    loader = importlib.machinery.SourceFileLoader(name, str(path))
    module = importlib.util.module_from_spec(importlib.util.spec_from_loader(name, loader))
    loader.exec_module(module)
    return module


def sidecar_source():
    """The Go source of dashboard-backup, without its tests."""
    files = sorted((ROOT / 'server/cmd/dashboard-backup').glob('*.go'))
    return '\n'.join(path.read_text(encoding='utf-8') for path in files if not path.name.endswith('_test.go'))


update = load('updater', ROOT / 'scripts/update')
backup = load('backup', ROOT / 'server/deploy/backup.py')
OLD = 'example/dashboard@sha256:' + 'a' * 64
NEW = 'example/dashboard@sha256:' + 'b' * 64
NEWER = 'example/dashboard@sha256:' + 'c' * 64
# systemd's stop, a lost SSH connection, Ctrl-C
STOP_SIGNALS = (signal.SIGTERM, signal.SIGHUP, signal.SIGINT)
# What dashboard-backup says about a checkpoint that it keeps because it cannot attribute it.
UNOWNED = 'an earlier copy of the database, .update-before.db, could not be matched to the update that saved it; it was kept'

LOOP_STARTED = 'Backup loop started.'


class DiscordSettingsTests(unittest.TestCase):
    def test_muted_updater_does_not_post(self):
        with patch.object(subprocess, 'run', return_value=subprocess.CompletedProcess([], 0, '{"enabled":false}')) as read, patch.object(update.urllib.request, 'urlopen') as post:
            self.assertTrue(update.notify('update failed', {'DISCORD_WEBHOOK_URL': 'https://discord.invalid/private'}, 'host.update.failed'))
        self.assertEqual(read.call_args.args[0][-1], 'host.update.failed')
        post.assert_not_called()

    def test_missing_invalid_or_unreachable_settings_fail_open(self):
        for result in [subprocess.CompletedProcess([], 1, ''), subprocess.CompletedProcess([], 0, 'invalid'), subprocess.CompletedProcess([], 0, '{"enabled":true}')]:
            with patch.object(subprocess, 'run', return_value=result):
                self.assertTrue(update.discord_enabled('host.update.failed'))
        with patch.object(subprocess, 'run', side_effect=subprocess.TimeoutExpired('docker', 8)):
            self.assertTrue(update.discord_enabled('host.update.failed'))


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
        self.alerts, self.alert_ids = [], []
        self.delivered = True  # what notify says about each alert
        self.containers = ''  # one-off containers of this update that still run
        self.container_filters, self.stopped_containers, self.stop_fails = [], [], False
        self.registry = True  # :prod can be read; it names NEW
        self.new_version = '0.18.0'
        self.revision = '86b8600' + 'a' * 33
        self.safe_checkpoint = {OLD: '1', NEW: '1', NEWER: '1'}  # the image label, '' on 1.0.0 and older
        self.checkpoint_version = {OLD: '1', NEW: '1', NEWER: '1'}  # what the binary itself answers
        self.update_tool = {OLD: '1', NEW: '1', NEWER: '1'}  # the label, '' on images whose cleanup trusts any checkpoint
        self.update_tool_version = {OLD: '1', NEW: '1', NEWER: '1'}
        self.backup_log = LOOP_STARTED  # of the backup service of the new version
        self.backup_label = '1'  # '' on images whose loop does not say that it started
        self.backup_state = 'running 0'  # its container: status and restarts
        self.foreign = False  # the checkpoint has no record of the update that saved it
        self.probes = []
        self.managed_source = None  # the managed bind source `docker compose config` reports
        self.environment = {}  # the dashboard's, as `docker compose config` reports it
        def killed(*_):
            raise SystemExit('killed')  # what a signal does to a script that does not handle it
        for number in STOP_SIGNALS:
            self.addCleanup(signal.signal, number, signal.signal(number, killed))

    def test_discord_check_only_executes_delivery_commands(self):
        with contextlib.chdir(self.deploy), patch.object(update, 'notify', return_value=True) as notify, patch.object(
                subprocess, 'run', return_value=subprocess.CompletedProcess([], 0, '', '')) as compose, patch(
                'sys.argv', ['update', '--deploy-dir', str(self.deploy), '--verify-discord']):
            update.main()
        self.assertIn('TEST', notify.call_args.args[0])
        for call in compose.call_args_list:
            self.assertEqual(call.args[0][:-5], ['docker', 'compose', '--env-file', '.env', '--env-file', 'prod-image.env', '-f', 'compose.cloudflare.yml'])
        self.assertEqual([call.args[0][-5:] for call in compose.call_args_list], [
            ['exec', '-T', 'dashboard', '/app/dashboard', 'verify-discord'],
            ['exec', '-T', 'backup', '/app/dashboard-backup', 'verify-discord']])
        self.assertFalse((self.deploy / '.update.lock').exists())

    def test_discord_check_reports_safe_reasons_then_summary(self):
        private = 'https://discord.invalid/api/webhooks/private-token'
        results = [
            subprocess.CompletedProcess([], 1, private, 'purchase notification: Discord webhook returned HTTP 429\n'
                'operations alert: Discord did not confirm message creation\n' + private),
            subprocess.CompletedProcess([], 1, private, 'Worker delivery test: backup sink returned status 502\n'
                'Backup service delivery test: Discord webhook request failed\n'
                'Worker delivery test: backup sink returned status 502 ' + private),
        ]
        err = io.StringIO()
        with contextlib.chdir(self.deploy), patch.object(update, 'notify', return_value=True), patch.object(
                subprocess, 'run', side_effect=results), patch('sys.argv', ['update', '--deploy-dir', str(self.deploy),
                '--verify-discord']), contextlib.redirect_stderr(err), self.assertRaises(SystemExit) as stopped:
            update.main()
        self.assertEqual(stopped.exception.code, 1)
        self.assertEqual(err.getvalue().splitlines(), [
            'dashboard: purchase notification: Discord webhook returned HTTP 429',
            'dashboard: operations alert: Discord did not confirm message creation',
            'backup: Worker delivery test: backup sink returned status 502',
            'backup: Backup service delivery test: Discord webhook request failed',
            'Discord delivery check failed for dashboard, backup',
        ])

    def test_discord_check_says_when_the_message_settings_could_not_be_read(self):
        unread = 'message settings could not be read; muted messages are tested too'
        for code, reported in ((0, []), (1, ['dashboard: could not complete the delivery check',
                                             'Discord delivery check failed for dashboard'])):
            results = [subprocess.CompletedProcess([], code, '', unread + '\nprivate detail\n'), subprocess.CompletedProcess([], 0, '', '')]
            out, err = io.StringIO(), io.StringIO()
            with self.subTest(code=code), contextlib.chdir(self.deploy), patch.object(update, 'notify', return_value=True), patch.object(
                    subprocess, 'run', side_effect=results), patch('sys.argv', ['update', '--deploy-dir', str(self.deploy),
                    '--verify-discord']), contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
                with self.assertRaises(SystemExit) if code else contextlib.nullcontext():
                    update.main()
                self.assertEqual(err.getvalue().splitlines(), ['dashboard: ' + unread] + reported)
                self.assertNotIn('muted checks were skipped', out.getvalue())

    def test_discord_check_claims_nothing_it_did_not_see(self):
        out = io.StringIO()
        with contextlib.chdir(self.deploy), patch.object(update, 'notify', return_value=True), patch.object(
                subprocess, 'run', return_value=subprocess.CompletedProcess([], 0, '', '')), patch('sys.argv', [
                'update', '--deploy-dir', str(self.deploy), '--verify-discord']), contextlib.redirect_stdout(out):
            update.main()
        self.assertEqual(out.getvalue(), 'Discord delivery checks completed.\n')

    def compose_config(self):
        """What `docker compose config --format json` prints for the deploy directory: the
        read-only secrets bind and, when set, the writable managed directory's."""
        volumes = [{'type': 'bind', 'source': str(self.deploy / 'secrets' / 'app'), 'target': '/run/secrets/app', 'read_only': True}]
        if self.managed_source is not None:
            volumes.append({'type': 'bind', 'source': str(self.managed_source), 'target': '/run/secrets/app-managed'})
        return json.dumps({'services': {'dashboard': {'volumes': volumes, 'environment': self.environment}}})

    def run_command(self, args, env=None, limit=None):
        if args[:3] == ['docker', 'buildx', 'imagetools']:
            if not self.registry:
                raise subprocess.CalledProcessError(1, args, stderr='401 Unauthorized: private-detail')
            return '{"digest":"' + NEW.partition('@')[2] + '"}'
        if args[:2] == ['docker', 'ps']:
            self.container_filters.append(args[-1])
            return self.containers
        if args[:2] == ['docker', 'stop']:
            if self.stop_fails:
                raise subprocess.CalledProcessError(1, args)
            self.containers = ''
            self.stopped_containers.append((args[2], len(self.calls)))
            return ''
        if args[:3] == ['docker', 'image', 'inspect']:
            self.assertEqual(args[4], '--format')
            if 'officerdashboard.checkpoint' in args[5]:
                if self.safe_checkpoint[args[3]] is None:
                    raise subprocess.CalledProcessError(1, args)
                return self.safe_checkpoint[args[3]]
            if 'officerdashboard.update-tool' in args[5]:
                return self.update_tool[args[3]]
            if 'officerdashboard.backup-loop' in args[5]:
                return self.backup_label
            if 'org.opencontainers.image.version' in args[5]:
                return self.new_version if args[3] == NEW else '0.17.0'
            return self.revision
        if args[:2] == ['docker', 'inspect']:
            self.assertEqual(args[2], 'backup-container')
            return self.backup_state
        if args[:2] == ['docker', 'run']:
            self.probes.append(args)
            if args[-1] == 'update-tool-version':
                if self.update_tool_version[args[-2]] is None:
                    raise subprocess.CalledProcessError(1, args)
                return self.update_tool_version[args[-2]]
            if self.checkpoint_version[args[-2]] is None:  # 1.0.0: unknown backup command
                raise subprocess.CalledProcessError(1, args)
            return self.checkpoint_version[args[-2]]
        args = args[8:]  # docker compose and the three configuration options
        self.calls.append((args, env['DASHBOARD_IMAGE']))
        if args[0] == 'config':
            return self.compose_config()
        if args[0] == 'logs':
            return 'an earlier line\n' + self.backup_log
        if args[0] == 'ps':
            return 'backup-container'
        command = next(arg for arg in reversed(args) if not arg.startswith('--'))
        if args[0] == 'stop' and self.failure == 'partial-stop':
            self.failure = None
            raise RuntimeError('dashboard stopped; backup stop failed')
        if args[0] == 'stop' and self.rollback_failure and self.db == 'migrated':
            raise RuntimeError('rollback stop failed')
        if command == 'sink-check' and self.failure == 'sink':
            raise RuntimeError('sink offline')
        if command == 'backup' and args[0] == 'run':
            if self.failure == 'backup':
                self.failure = None
                raise RuntimeError('sink offline')
            return 'a' * 32
        if command == 'checkpoint':
            if self.foreign:
                raise RuntimeError('a checkpoint already exists')
            self.assertIsNone(self.checkpoint, 'original checkpoint overwritten')
            self.checkpoint = self.db
        if command == 'migrate' and self.failure == 'migrate':
            raise RuntimeError('candidate migration failed')
        if args == ['up', '-d', '--no-deps', 'backup'] and self.failure == 'sidecar':
            self.failure = None
            raise RuntimeError('backup service infrastructure failed')
        if args[0] == 'up' and 'dashboard' in args and env['DASHBOARD_IMAGE'] == NEW:
            self.db = 'migrated'
            if self.failure == 'startup':
                raise RuntimeError('candidate startup failed after migration')
        if command == 'rollback':
            if self.checkpoint is None:
                raise RuntimeError('there is no checkpoint')
            self.db = self.checkpoint
        if command == 'cleanup':
            if self.foreign and self.update_tool[env['DASHBOARD_IMAGE']] == '1':
                raise subprocess.CalledProcessError(1, args, stderr='Backup cleanup failed: ' + UNOWNED + '\n')
            self.checkpoint = None
        return ''

    def poll(self, *options, image=NEW, command=None):
        cwd = Path.cwd()
        try:
            with patch.object(update, 'run', command or self.run_command), patch.object(update, 'notify', lambda msg, _, message_id=None: self.alerts.append(msg) or self.alert_ids.append(message_id) or self.delivered), patch('sys.argv', ['update', '--deploy-dir', str(self.deploy), *(['--image', image] if image else []), *options]):
                update.main()
        finally:
            os.chdir(cwd)

    def test_success_alert_uses_release_version_and_journal_keeps_digest(self):
        with patch('sys.stderr', new_callable=io.StringIO) as journal:
            self.poll()
        self.assertEqual(self.alerts, ['Production update succeeded: 0.18.0'])
        self.assertIn(NEW, journal.getvalue())

    def test_non_release_label_keeps_dev_version(self):
        self.new_version = '0.18.0-dev+86b8600'
        with patch.object(update, 'run', self.run_command):
            self.assertEqual(update.image_version(NEW), self.new_version)

    def test_main_and_missing_version_use_short_revision(self):
        for label in ('main', '', '<no value>'):
            with self.subTest(label=label):
                self.new_version = label
                with patch.object(update, 'run', self.run_command):
                    self.assertEqual(update.image_version(NEW), '86b8600')

    def test_image_without_oci_metadata_has_safe_fallback(self):
        self.new_version = self.revision = '<no value>'
        with patch.object(update, 'run', self.run_command):
            self.assertEqual(update.image_version(NEW), 'unknown version')

    def test_failed_candidate_and_restored_image_use_versions(self):
        self.failure = 'startup'
        with self.assertRaises(RuntimeError):
            self.poll()
        message, = self.alerts
        self.assertIn('0.18.0', message)
        self.assertIn('0.17.0', message)
        self.assertIn('database restored', message)
        self.assertIn('Snapshot: ' + 'a' * 32, message)
        self.assertNotIn('@sha256:', message)

    def test_poll_uses_pinned_repository_and_project_env_file(self):
        self.state.write_text('DASHBOARD_IMAGE=registry.example.org/club/dashboard@sha256:' + 'a' * 64 + '\n')
        self.deploy.joinpath('.env').write_text('COMPOSE_PROJECT_NAME=another-club\nTUNNEL_NET=10.250.90\n')
        def command(args, env=None, limit=None):
            if args[:3] == ['docker', 'buildx', 'imagetools']:
                self.assertEqual(args[4], 'registry.example.org/club/dashboard:prod')
                return '{"digest":"sha256:' + 'b' * 64 + '"}'
            if args[:3] == ['docker', 'image', 'inspect']:
                return '1' if 'officerdashboard.' in args[5] else '0.18.0'
            if args[:2] == ['docker', 'inspect']:
                return 'running 0'
            if args[:2] == ['docker', 'run']:
                return '1'
            if args[8:9] == ['config']:
                return self.compose_config()
            self.assertEqual(args[2:8], ['--env-file', str(self.deploy / '.env'), '--env-file', str(self.state), '-f', str(self.deploy / 'compose.cloudflare.yml')])
            return LOOP_STARTED if args[8] == 'logs' else ''
        self.poll(image=None, command=command)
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
                def command(args, env=None, limit=None):
                    if args[:3] == ['docker', 'buildx', 'imagetools']:
                        self.assertEqual(args[4], repository + ':prod')
                        return '{"digest":"sha256:' + 'b' * 64 + '"}'
                    if args[8:9] == ['config']:
                        return self.compose_config()
                    if 'officerdashboard.' in args[-1] or args[:2] == ['docker', 'run']:
                        return '1'
                    if args[:2] == ['docker', 'inspect']:
                        return 'running 0'
                    return LOOP_STARTED if args[8:9] == ['logs'] else ''
                self.poll(image=None, command=command)
                self.assertEqual(update.dotenv(self.state)['DASHBOARD_IMAGE'], repository + '@sha256:' + 'b' * 64)

    def test_poll_rejects_unpinned_or_missing_image_before_docker(self):
        for contents in ['DASHBOARD_IMAGE=repo:prod\n', '', 'DASHBOARD_IMAGE=\n']:
            with self.subTest(contents=contents):
                self.state.write_text(contents)
                command = unittest.mock.Mock()
                with self.assertRaisesRegex(ValueError, 'previous image must be pinned by digest'):
                    self.poll(image=None, command=command)
                command.assert_not_called()

    def test_sink_outage_retries_same_image_automatically(self):
        self.failure = 'backup'
        with self.assertRaises(RuntimeError):
            self.poll()
        self.assertFalse((self.deploy / 'rejected-prod-image').exists())
        self.assertIn('Original database retained.', self.alerts[0])
        self.assertNotIn('Snapshot:', self.alerts[0])
        self.poll()
        self.assertEqual(update.dotenv(self.state)['DASHBOARD_IMAGE'], NEW)

    def test_alerts_give_the_reason_of_a_failed_backup(self):
        real = self.run_command
        for restart_fails, outcome in ((False, 'Original database retained.'), (True, 'rollback FAILED')):
            def command(args, env=None, limit=None):
                output = real(args, env)
                if args[8:9] == ['run'] and '/app/dashboard-backup' in args:
                    self.assertNotIn('-e', args, 'the tool must send its own alert too: it has its own webhook and switches')
                    if args[-1] == 'backup':
                        raise subprocess.CalledProcessError(1, args, stderr='private-detail\nBackup backup failed: backup sink returned status 403\n')
                if restart_fails and args[8:9] == ['up']:
                    raise RuntimeError('cannot restart')
                return output
            self.alerts.clear()
            with self.subTest(restart_fails=restart_fails), patch.object(self, 'run_command', command):
                with self.assertRaises((subprocess.CalledProcessError, RuntimeError)):
                    self.poll('--retry')
                message, = self.alerts
                self.assertIn(outcome, message)
                self.assertIn(' Reason: backup sink returned status 403.', message)
                self.assertNotIn('private-detail', message)

    def assert_live_without_backups(self):
        """The new version and what was saved in it stay; the one alert says that backups are off."""
        self.assertEqual(self.db, 'migrated + new write')
        self.assertEqual(update.dotenv(self.state)['DASHBOARD_IMAGE'], NEW)
        self.assertNotIn('rollback', [self.step(args) for args, _ in self.calls])
        self.assertIsNone(self.checkpoint)
        for name in ('update-recovery-required.json', 'rejected-prod-image', 'update-retry.json'):
            self.assertFalse((self.deploy / name).exists(), name)
        message, = self.alerts
        self.assertIn('0.18.0 is live and stays. Its backup service did not start', message)

    def write_after_health(self, args, env=None, limit=None):
        result = self.run_command(args, env, limit)
        if args[-1] == 'healthcheck' and env['DASHBOARD_IMAGE'] == NEW:
            self.db += ' + new write'  # the tunnel is online
        return result

    def test_backup_service_that_does_not_start_keeps_the_new_version_and_its_writes(self):
        self.failure = 'sidecar'
        with self.assertRaises(SystemExit) as stopped:
            self.poll(command=self.write_after_health)
        self.assertEqual(stopped.exception.code, 1)
        self.assert_live_without_backups()
        calls = len(self.calls)
        self.poll()
        self.assertEqual(len(self.calls), calls, 'the update is done')

    def test_backup_loop_that_never_starts_is_no_success(self):
        # `up -d` succeeds each time. An older image cannot say that its loop started.
        silent = 'cannot read backup secret file'
        for label, state, log in (('1', 'running 0', silent), ('1', 'restarting 3', silent), ('', 'restarting 3', silent), ('', 'running 3', silent),
                                  ('', 'exited 0', silent), ('1', 'restarting 1', LOOP_STARTED), ('1', 'exited 0', LOOP_STARTED)):
            with self.subTest(label=label, state=state, log=log), patch.object(update.time, 'sleep') as sleep:
                self.state.write_text('DASHBOARD_IMAGE=' + OLD + '\n')
                self.db, self.backup_log, self.backup_label, self.backup_state = 'before', log, label, state
                self.alerts.clear()
                with self.assertRaises(SystemExit):
                    self.poll(command=self.write_after_health)
                self.assert_live_without_backups()
                self.assertEqual(sum(call.args[0] for call in sleep.call_args_list), 60 if log == silent else 0)

    def test_backup_loop_that_starts_late_is_a_success(self):
        logs = iter((subprocess.CalledProcessError(1, 'docker'), '', LOOP_STARTED))
        def command(args, env=None, limit=None):
            result = self.run_command(args, env, limit)
            if args[8:9] != ['logs']:
                return result
            if isinstance(log := next(logs), Exception):
                raise log
            return log
        with patch.object(update.time, 'sleep'):
            self.poll(command=command)
        self.assertEqual(self.alerts, ['Production update succeeded: 0.18.0'])

    def test_older_image_whose_backup_container_keeps_running_is_a_success(self):
        self.backup_log = self.backup_label = ''
        with patch.object(update.time, 'sleep'):
            self.poll()
        self.assertEqual(self.alerts, ['Production update succeeded: 0.18.0'])

    def test_release_image_says_that_its_backup_loop_started(self):
        dockerfile = (ROOT / 'server/Dockerfile').read_text()
        self.assertIn('LABEL ' + update.LOOP_LABEL + '="1"\n', dockerfile[dockerfile.index(' AS runtime\n'):])
        self.assertEqual(update.LOOP_STARTED, LOOP_STARTED)
        self.assertIn('const loopStarted = "' + LOOP_STARTED + '"', (ROOT / 'server/cmd/dashboard-backup/version.go').read_text(encoding='utf-8'))

    def test_alert_about_missing_backups_is_sent_before_the_marker_is_removed(self):
        self.failure = 'sidecar'
        def command(args, env=None, limit=None):
            if 'cleanup' in args and '--leftover' not in args:
                raise KeyboardInterrupt  # a power cut
            return self.write_after_health(args, env, limit)
        with self.assertRaises(KeyboardInterrupt):
            self.poll(command=command)
        self.assertFalse((self.deploy / 'update-recovery-required.json').exists())
        self.assertIn('backup service did not start', self.alerts[0])

    def assert_waits_for_the_operator(self):
        """The new version runs with what was saved in it; the marker blocks and reports every later update."""
        self.assertEqual(self.db, 'migrated + new write')
        self.assertEqual(self.checkpoint, 'before')
        self.assertNotIn('rollback', [self.step(args) for args, _ in self.calls])
        self.assertEqual(self.recovery_marker()['phase'], 'candidate-started')
        self.assertFalse((self.deploy / 'rejected-prod-image').exists())
        self.assertIn('keep the candidate', self.recovery_decision('candidate-started', 'previous' if OLD in self.state.read_text() else 'candidate'))
        calls = len(self.calls)
        self.alerts.clear()
        with self.assertRaisesRegex(RuntimeError, 'operator recovery'):
            self.poll()
        self.assertEqual(len(self.calls), calls)
        self.assertIn('recovery required', self.alerts[0])
        self.assertEqual(self.alert_ids[-1], 'host.update.blocked')

    def test_undelivered_alert_about_missing_backups_keeps_the_marker(self):
        webhook = 'DISCORD_WEBHOOK_URL=https://discord.invalid/private\n'
        for name, contents, enabled in (('refused', webhook, True), ('missing', '', True), ('switched off', webhook, False)):
            with self.subTest(webhook=name):
                (self.deploy / 'dashboard.env').write_text(contents)
                self.state.write_text('DASHBOARD_IMAGE=' + OLD + '\n')
                self.db, self.checkpoint, self.failure = 'before', None, 'sidecar'
                with patch.object(update, 'run', self.write_after_health), patch.object(update, 'discord_enabled', return_value=enabled), patch.object(
                        update.urllib.request, 'urlopen', side_effect=OSError('403')), patch(
                        'sys.argv', ['update', '--deploy-dir', str(self.deploy), '--image', NEW]), contextlib.chdir(
                        self.deploy), self.assertRaises(SystemExit):
                    update.main()
                self.assertEqual(update.dotenv(self.state)['DASHBOARD_IMAGE'], NEW)
                self.assert_waits_for_the_operator()
                (self.deploy / 'update-recovery-required.json').unlink()

    def test_healthy_version_whose_pin_cannot_be_written_stays(self):
        real = update.persist
        for replaced, failure in ((False, None), (True, None), (False, 'sidecar')):  # replaced: only syncing the directory fails
            with self.subTest(replaced=replaced, failure=failure):
                self.state.write_text('DASHBOARD_IMAGE=' + OLD + '\n')
                self.db, self.checkpoint, self.failure = 'before', None, failure
                self.alerts.clear()
                self.calls.clear()
                def persist(path, value, mode=None):
                    if path != self.state or replaced:
                        real(path, value, mode)
                    if path == self.state:
                        raise OSError('disk full')
                with patch.object(update, 'persist', persist), self.assertRaises(SystemExit) as stopped:
                    self.poll(command=self.write_after_health)
                self.assertEqual(stopped.exception.code, 1)
                self.assertIn((['up', '-d', '--no-deps', 'backup'], NEW), self.calls)
                message, = self.alerts
                self.assertIn('prod-image.env could not be written', message)
                self.assertEqual(self.alert_ids[-1], 'host.update.failed', 'not the switch of the daily repeat')
                self.assertEqual('no backups are taken' in message, failure == 'sidecar')
                self.assert_waits_for_the_operator()
                (self.deploy / 'update-recovery-required.json').unlink()

    def test_power_cut_before_the_backup_service_starts_keeps_the_new_version(self):
        for step in (['up', '-d', '--no-deps', 'backup'], ['logs', '--no-log-prefix', 'backup']):
            with self.subTest(step=step):
                self.lose_power(lambda args, env: args == step)
                self.assertEqual(update.dotenv(self.state)['DASHBOARD_IMAGE'], NEW)
                self.assertEqual(self.recovery_marker()['phase'], 'candidate-started')
                self.assertIn('keep the candidate', self.recovery_decision('candidate-started', 'candidate'))
                with self.assertRaisesRegex(RuntimeError, 'operator recovery'):
                    self.poll()
                (self.deploy / 'update-recovery-required.json').unlink()
                self.state.write_text('DASHBOARD_IMAGE=' + OLD + '\n')
                self.db, self.checkpoint = 'before', None

    def poll_at(self, minute, *options, failure=None, image=NEW):
        """One poll at that minute; True when it tried to update."""
        self.failure = failure
        calls = len(self.calls)
        clock = types.SimpleNamespace(time=lambda: 1_800_000_000 + minute * 60, sleep=lambda _: None)
        with patch.object(update, 'time', clock):
            if failure:
                with contextlib.suppress(RuntimeError):
                    self.poll(*options, image=image)
            else:
                self.poll(*options, image=image)
        return len(self.calls) > calls

    def alerted(self, minutes, image=NEW):
        """The minutes at which a poll that ends in an error sent an alert."""
        sent = []
        for minute in minutes:
            count = len(self.alerts)
            with patch.object(update, 'time', types.SimpleNamespace(time=lambda: 1_800_000_000 + minute * 60)), self.assertRaises(Exception):
                self.poll(image=image)
            sent += [minute] * (len(self.alerts) - count)
        return sent

    def test_recovery_alert_is_repeated_daily_and_sent_at_once_for_another_update(self):
        marker = self.deploy / 'update-recovery-required.json'
        marker.write_text('{"transaction": "one"}')
        os.utime(marker, (1, 1))
        self.assertEqual(self.alerted(range(0, 48 * 60, 5)), [0, 24 * 60])
        marker.write_text('{"transaction": "two"}')
        os.utime(marker, (2, 2))
        self.assertEqual(self.alerted(range(48 * 60 - 5, 49 * 60, 5)), [48 * 60 - 5])

    def test_refusal_that_stops_nothing_is_not_sent_on_every_poll(self):
        self.managed_source = 'relative/managed'
        self.assertEqual(self.alerted(range(0, 13 * 60, 5)), [0, 6 * 60, 12 * 60])
        self.managed_source = None
        self.safe_checkpoint = {OLD: '', NEW: ''}  # another reason is sent at once
        self.assertEqual(self.alerted(range(13 * 60, 20 * 60, 5)), [13 * 60, 19 * 60])

    def test_unreadable_registry_is_reported_after_several_failures_in_a_row(self):
        self.registry = False
        with patch('sys.stdout', new_callable=io.StringIO) as journal:
            self.assertEqual(self.alerted([0, 5], image=None), [])
        self.assertEqual(journal.getvalue().count('cannot be read from the registry. Check `docker login`'), 2)
        self.registry = True
        self.state.write_text('DASHBOARD_IMAGE=' + NEW + '\n')
        self.poll_at(10, image=None)  # the outage is over
        self.registry = False
        self.assertEqual(self.alerted(range(15, 12 * 60, 5), image=None), [25, 25 + 6 * 60])
        self.registry = True
        self.poll_at(12 * 60, image=None)
        self.registry = False  # a new outage does not wait for the last one's 6 hours
        self.assertEqual(self.alerted(range(12 * 60 + 5, 13 * 60, 5), image=None), [12 * 60 + 15])
        self.assertNotIn('private-detail', ''.join(self.alerts))
        self.assertEqual(self.calls, [])
        (self.deploy / '.update.lock').unlink()
        with patch.object(Path, 'write_text', side_effect=OSError('disk full')):
            self.assertEqual(self.alerted([24 * 60, 24 * 60 + 5], image=None), [24 * 60, 24 * 60 + 5])

    def test_failed_pull_is_alerted_per_try_or_every_6_hours_when_no_wait_can_be_saved(self):
        real, persist = self.run_command, update.persist
        def command(args, env=None, limit=None):
            if args[8:9] == ['pull']:
                raise subprocess.CalledProcessError(1, args)
            return real(args, env)
        def unsaved(path, value, mode=None):
            if path.name == 'update-retry.json':
                raise OSError('read-only')
            persist(path, value, mode)
        def alerted(minutes):
            sent = []
            for minute in minutes:
                count = len(self.alerts)
                with patch.object(update, 'time', types.SimpleNamespace(time=lambda: 1_800_000_000 + minute * 60)), contextlib.suppress(
                        subprocess.CalledProcessError):
                    self.poll()
                sent += [minute] * (len(self.alerts) - count)
            return sent
        with patch.object(self, 'run_command', command):
            self.assertEqual(alerted(range(0, 8 * 60, 5)), [0, 5, 65, 65 + 6 * 60])
            (self.deploy / 'update-retry.json').unlink()
            with patch.object(update, 'persist', unsaved):
                self.assertEqual(alerted(range(12 * 60, 20 * 60, 5)), [12 * 60, 18 * 60])

    def test_registry_answer_without_a_digest_counts_as_an_outage(self):
        real = self.run_command
        def command(args, env=None, limit=None):
            if args[:3] == ['docker', 'buildx', 'imagetools']:
                return '{"digest": ""}'
            return real(args, env)
        with patch.object(self, 'run_command', command):
            self.assertEqual(self.alerted(range(0, 30, 5), image=None), [10])

    def test_hung_registry_lookup_is_ended(self):
        began = time.monotonic()
        with self.assertRaises(subprocess.CalledProcessError):
            update.run([sys.executable, '-c', 'import time; time.sleep(30)'], limit=1)
        self.assertLess(time.monotonic() - began, 10)
        limits, real = [], self.run_command
        def command(args, env=None, limit=None):
            limits.append(limit)
            return real(args, env)
        with patch.object(self, 'run_command', command):
            self.poll(image=None)
        self.assertTrue(0 < limits[0] < 5 * 60, limits[0])

    def test_repeated_alert_is_never_lost(self):
        self.managed_source = 'relative/managed'
        for delivered in (None, 'muted'):  # not delivered: the next poll sends it
            self.delivered = delivered
            self.assertEqual(self.alerted([0, 5]), [0, 5])
        self.delivered = True
        with patch.object(Path, 'write_text', side_effect=OSError('disk full')):
            self.assertEqual(self.alerted([10, 15]), [10, 15])
        for contents in ['', '[]', '[' * 100_000, 'null', '{"%s": "x"}' % 'x']:
            (self.deploy / '.update.lock').write_text(contents)
            self.assertEqual(self.alerted([20, 25]), [20], contents[:20])
        self.assertEqual(self.alerted([0]), [0])  # the clock was set back

    def test_each_new_try_after_a_lasting_failure_waits_longer(self):
        # The timer polls every five minutes; the cause lasts all day.
        for failure in ('backup', 'sink'):
            with self.subTest(failure=failure):
                self.state.write_text('DASHBOARD_IMAGE=' + OLD + '\n')
                self.db = 'before'
                self.alerts.clear()
                tries = [minute for minute in range(0, 24 * 60, 5) if self.poll_at(minute, failure=failure)]
                self.assertEqual(tries, [0, 5, 65, 425, 785, 1145])
                self.assertEqual(len(self.alerts), len(tries))
                self.assertNotIn('--retry', self.alerts[0])  # the next poll tries again
                self.assertIn('in 1 h', self.alerts[1])
                self.assertIn('in 6 h', self.alerts[2])
                self.assertIn('--retry', self.alerts[2])
                self.assertFalse((self.deploy / 'rejected-prod-image').exists())
                (self.deploy / 'update-retry.json').unlink()
        self.assertTrue(self.poll_at(0))
        self.assertEqual(update.dotenv(self.state)['DASHBOARD_IMAGE'], NEW)

    def test_retry_and_a_newly_approved_image_do_not_wait(self):
        for options, image in [(['--retry'], NEW), ([], NEWER)]:
            with self.subTest(options=options, image=image):
                self.state.write_text('DASHBOARD_IMAGE=' + OLD + '\n')
                self.db = 'before'
                for minute in (0, 5):
                    self.assertTrue(self.poll_at(minute, failure='backup'))
                with patch('sys.stderr', new_callable=io.StringIO) as journal:
                    self.assertFalse(self.poll_at(10))
                self.assertIn('--retry', journal.getvalue())
                self.assertTrue(self.poll_at(10, *options, image=image))
                self.assertEqual(update.dotenv(self.state)['DASHBOARD_IMAGE'], image)
                self.assertFalse((self.deploy / 'update-retry.json').exists())

    def test_another_approved_image_ends_the_wait(self):
        # The club approves the installed or a rejected image, then the failing one again.
        (self.deploy / 'rejected-prod-image').write_text(NEWER + '\n')
        for between in (OLD, NEWER):
            with self.subTest(between=between):
                self.assertEqual([self.poll_at(minute, failure='backup') for minute in (0, 5, 65, 70)], [True, True, True, False])
                self.assertFalse(self.poll_at(75, image=between))
                self.assertFalse((self.deploy / 'update-retry.json').exists())
                self.assertTrue(self.poll_at(80, failure='backup'))
                self.assertTrue(self.poll_at(85, failure='backup'))
                (self.deploy / 'update-retry.json').unlink()

    def test_failed_retry_of_a_rejected_image_asks_for_another_retry(self):
        # What rejected the image still holds, so no later poll tries it again by itself.
        (self.deploy / 'rejected-prod-image').write_text(NEW + '\n')
        for minute, failure in ((0, 'backup'), (5, 'sink')):
            with self.subTest(failure=failure):
                self.assertTrue(self.poll_at(minute, '--retry', failure=failure))
                self.assertIn('not tried again automatically', self.alerts[-1])
                self.assertIn('--retry', self.alerts[-1])
                self.assertNotIn('Next try', self.alerts[-1])
        self.assertFalse(any(self.poll_at(minute) for minute in range(15, 48 * 60, 5)))
        self.assertTrue(self.poll_at(48 * 60, '--retry'))
        self.assertEqual(update.dotenv(self.state)['DASHBOARD_IMAGE'], NEW)

    def test_unusable_wait_record_never_blocks_an_update(self):
        for contents in ['', '[]', '{}', '{"candidate": "%s", "failures": "x", "failed_at": 0}' % NEW,
                         json.dumps({'candidate': NEW, 'failures': 3, 'failed_at': 1_900_000_000}),  # the clock was set back
                         '{"candidate": "%s", "failures": %s, "failed_at": 0}' % (NEW, '9' * 4300),
                         '{"candidate": "%s", "failures": 1e999, "failed_at": 0}' % NEW,
                         '{"candidate": "%s", "failures": true, "failed_at": 0}' % NEW,
                         '{"candidate": "%s", "failures": -1, "failed_at": 1800000000}' % NEW,
                         '{"candidate": "%s", "failures": 3, "failed_at": NaN}' % NEW,
                         '{"candidate": "%s", "failures": 3, "failed_at": %s}' % (NEW, '9' * 4000),
                         '[' * 100_000]:
            with self.subTest(contents=contents[:120]):
                self.state.write_text('DASHBOARD_IMAGE=' + OLD + '\n')
                (self.deploy / 'update-retry.json').write_text(contents)
                self.db = 'before'
                self.assertTrue(self.poll_at(0))
                # Nor does it get in the way of bringing the previous version back.
                self.state.write_text('DASHBOARD_IMAGE=' + OLD + '\n')
                self.db = 'before'
                (self.deploy / 'update-retry.json').write_text(contents)
                self.assertTrue(self.poll_at(0, failure='backup'))
                self.assert_previous_is_back()
                self.assertEqual((self.deploy / 'update-retry.json').read_text()[:200],
                                 json.dumps({'candidate': NEW, 'failures': 1, 'failed_at': 1_800_000_000}) + '\n')

    def assert_previous_is_back(self):
        """The last start was the previous version's, it was healthy and nothing stopped it. What
        is cleaned up after that has its own tests."""
        start = max(i for i, (args, _) in enumerate(self.calls) if args[0] == 'up')
        self.assertEqual(self.calls[start:start + 2], [(['up', '-d', '--no-deps', 'dashboard', 'backup'], OLD),
                                                       (['exec', '-T', 'dashboard', '/app/dashboard', 'healthcheck'], OLD)])
        self.assertNotIn('stop', [args[0] for args, _ in self.calls[start:]])
        self.assertFalse((self.deploy / 'update-recovery-required.json').exists())
        self.assertEqual(update.dotenv(self.state)['DASHBOARD_IMAGE'], OLD)

    def test_failing_to_record_a_wait_does_not_stop_the_recovery(self):
        persist = update.persist
        for error in (OSError('disk full'), ValueError('too many digits'), RecursionError()):
            with self.subTest(error=error):
                attempts = []
                def broken(path, value, mode=None):
                    if path.name == 'update-retry.json':
                        attempts.append(value)
                        raise error
                    persist(path, value, mode)
                with patch.object(update, 'persist', broken):
                    self.poll_at(0, failure='backup')
                self.assertEqual(len(attempts), 1, 'the updater did not try to record the wait')
                self.assert_previous_is_back()
                self.assertIn('Original database retained', self.alerts[-1])

    def test_unremovable_wait_record_does_not_skip_the_checkpoint_cleanup(self):
        (self.deploy / 'update-retry.json').mkdir()
        self.poll()
        self.assertIsNone(self.checkpoint)
        self.assertEqual(self.alerts, ['Production update succeeded: 0.18.0'])

    def test_unusable_sink_stops_nothing(self):
        self.failure = 'sink'
        with self.assertRaisesRegex(RuntimeError, 'sink offline'):
            self.poll()
        self.assertNotIn('stop', [args[0] for args, _ in self.calls])
        self.assertFalse((self.deploy / 'update-recovery-required.json').exists())
        self.assertIn('before stopping the application', self.alerts[0])

    def test_refused_sink_check_removes_no_earlier_copy(self):
        self.checkpoint, self.failure = 'earlier', 'sink'
        with self.assertRaisesRegex(RuntimeError, 'sink offline'):
            self.poll()
        self.assertEqual(self.checkpoint, 'earlier')
        self.assertFalse([args for args, _ in self.calls if 'cleanup' in args])

    def test_copy_of_unknown_origin_is_kept_and_reported_before_anything_stops(self):
        self.checkpoint, self.foreign = 'theirs', True
        with self.assertRaises(subprocess.CalledProcessError):
            self.poll()
        self.assertEqual(self.checkpoint, 'theirs')
        self.assertNotIn('stop', [args[0] for args, _ in self.calls])
        self.assertFalse((self.deploy / 'update-recovery-required.json').exists())
        message, = self.alerts
        self.assertIn('before stopping the application', message)
        self.assertIn('/data/.update-before.db', message)
        self.assertIn('diagnostic("' + UNOWNED + '")', sidecar_source())

    def test_tool_that_trusts_any_checkpoint_is_not_used(self):
        # Both images save a checkpoint safely, but only one refuses to remove a copy that this
        # update did not save. Such a copy appears after the leftovers were removed.
        def command(args, env=None, limit=None):
            result = self.run_command(args, env)
            if args[-1] == 'backup' and args[8] == 'run':
                self.checkpoint, self.foreign = 'theirs', True
            return result
        for old, new, tool in (('', '1', NEW), ('1', '', OLD), ('1', '1', OLD)):
            with self.subTest(old=old, new=new):
                self.update_tool = {OLD: old, NEW: new}
                self.checkpoint, self.foreign = None, False
                self.calls.clear()
                with patch.object(update, 'run', command), patch.object(update, 'notify') as notify, patch(
                        'sys.argv', ['update', '--deploy-dir', str(self.deploy), '--image', NEW, '--retry']), contextlib.chdir(
                        self.deploy), self.assertRaisesRegex(RuntimeError, 'a checkpoint already exists'):
                    update.main()
                self.assertEqual(self.checkpoint, 'theirs')
                self.assertEqual({image for name, image in self.maintenance_images() if name != 'backup'}, {tool})
                self.assertIn((['up', '-d', '--no-deps', 'dashboard', 'backup'], OLD), self.calls)
                self.assertEqual(self.db, 'before')
                self.assertIn('follow the update recovery runbook, phase original-ready', notify.call_args.args[0])
                marker = self.recovery_marker()
                self.assertEqual((marker['phase'], marker['maintenance']), ('original-ready', tool))
                (self.deploy / 'update-recovery-required.json').unlink()

    def test_failed_cleanup_after_a_good_rollback_keeps_the_marker_and_is_no_failed_rollback(self):
        # Unless the clean-up ran, nothing says whose the checkpoint is: the next update could remove another's.
        for failure in ('migrate', 'startup'):
            with self.subTest(failure=failure):
                self.failure, self.checkpoint, self.db = failure, None, 'before'
                def command(args, env=None, limit=None):
                    if any(arg.startswith('--transaction=') for arg in args) and 'cleanup' in args:
                        raise RuntimeError('could not start the container')
                    return self.run_command(args, env)
                with patch.object(update, 'run', command), patch.object(update, 'notify') as notify, patch(
                        'sys.argv', ['update', '--deploy-dir', str(self.deploy), '--image', NEW, '--retry']), contextlib.chdir(
                        self.deploy), self.assertRaisesRegex(RuntimeError, 'failed'):
                    update.main()
                self.assertEqual(self.db, 'before')
                self.assertEqual(update.dotenv(self.state)['DASHBOARD_IMAGE'], OLD)
                self.assertEqual(self.recovery_marker()['phase'], 'original-ready')
                notify.assert_called_once()
                self.assertEqual(notify.call_args.args[2], 'host.update.reverted')
                self.assertIn('Temporary update files could not be removed, so updates wait', notify.call_args.args[0])
                (self.deploy / 'update-recovery-required.json').unlink()

    def test_hung_cleanup_does_not_delay_the_restart(self):
        self.failure = 'migrate'
        with patch.object(update, 'STEP_GRACE', 1, create=True), patch.object(update, 'RECOVERY_LIMIT', 2, create=True):
            alerts, took = self.stop_while_running('cleanup', OLD, 'pass', after='checkpoint')
        self.assertLess(took, 10)
        self.assertEqual(self.db, 'before')
        restart = next(i for i, (args, _) in enumerate(self.calls) if args[0] == 'up')
        cleanup = next(i for i, (args, _) in enumerate(self.calls) if 'cleanup' in args and '--leftover' not in args)
        self.assertLess(restart, cleanup, 'the previous version starts before the clean-up')
        self.assertEqual(self.recovery_marker()['phase'], 'original-ready')
        self.assertEqual(alerts, ['host.update.reverted'])

    def test_update_stops_nothing_when_no_tool_tells_checkpoints_apart(self):
        for label, answer, reason in (('', '1', 'Nothing was stopped'), ('1', None, 'does not match its label')):
            with self.subTest(label=label):
                self.update_tool = {OLD: label, NEW: label}
                self.update_tool_version = {OLD: answer, NEW: answer}
                self.calls.clear()
                with self.assertRaisesRegex(update.NoSafeCheckpointError, reason):
                    self.poll()
                self.assertEqual([args[0] for args, _ in self.calls], ['config', 'pull'])

    def test_recovery_accepts_an_image_without_the_newer_tool(self):
        # A marker from before can name one, and it restores its own checkpoint safely.
        self.update_tool[NEW], self.update_tool_version[NEW] = '', None
        self.assertEqual(self.operator('--check-image', NEW)[0], 0)

    def test_release_image_carries_the_update_tool_label(self):
        dockerfile = (ROOT / 'server/Dockerfile').read_text()
        self.assertIn('LABEL officerdashboard.update-tool="1"\n', dockerfile[dockerfile.index(' AS runtime\n'):])
        tool = sidecar_source()
        self.assertIn('const updateToolVersion = "1"', tool)
        self.assertIn('case "sink-check":', tool)
        self.assertEqual((update.UPDATE_TOOL, update.UPDATE_TOOL_VERSION), ('officerdashboard.update-tool', '1'))

    def test_update_that_saved_no_checkpoint_removes_none(self):
        # A checkpoint that appears after the leftover cleanup was saved by somebody else.
        self.failure = 'backup'
        with self.assertRaisesRegex(RuntimeError, 'sink offline'):
            self.poll()
        self.assertEqual([args[-1] for args, _ in self.calls if 'cleanup' in args], ['--leftover'])
        self.assertFalse((self.deploy / 'update-recovery-required.json').exists())

    def test_leftover_checkpoint_of_a_closed_update_is_removed_first(self):
        # A failed cleanup after an earlier, committed update leaves its checkpoint behind.
        self.checkpoint = 'stale'
        self.poll()
        self.assertEqual(update.dotenv(self.state)['DASHBOARD_IMAGE'], NEW)

    def test_interrupted_update_never_leaves_an_earlier_checkpoint_to_restore(self):
        self.checkpoint = 'stale'
        def power_loss(args, env=None, limit=None):
            if args[8:9] == ['stop']:
                raise KeyboardInterrupt  # not an Exception: the script gets no chance to recover
            return self.run_command(args, env)
        with patch.object(update, 'run', power_loss), patch.object(update, 'notify'), patch(
                'sys.argv', ['update', '--deploy-dir', str(self.deploy), '--image', NEW]), contextlib.chdir(
                self.deploy), self.assertRaises(KeyboardInterrupt):
            update.main()
        self.assertTrue((self.deploy / 'update-recovery-required.json').exists())
        self.assertIsNone(self.checkpoint)

    def test_failed_leftover_cleanup_stops_nothing(self):
        def command(args, env=None, limit=None):
            if 'cleanup' in args:
                raise RuntimeError('data volume is read-only')
            return self.run_command(args, env)
        with patch.object(update, 'run', command), patch.object(update, 'notify') as notify, patch(
                'sys.argv', ['update', '--deploy-dir', str(self.deploy), '--image', NEW]), contextlib.chdir(
                self.deploy), self.assertRaises(RuntimeError):
            update.main()
        self.assertNotIn('stop', [args[0] for args, _ in self.calls])
        self.assertFalse((self.deploy / 'update-recovery-required.json').exists())
        self.assertIn('before stopping the application', notify.call_args.args[0])

    def step(self, args):
        return args[0] if args[0] in ('stop', 'up', 'pull') else next(arg for arg in reversed(args) if not arg.startswith('--'))

    def stop_at(self, step, image, number):
        """An update that gets that signal during that step."""
        def command(args, env=None, limit=None):
            result = self.run_command(args, env)
            if args[:2] == ['docker', 'compose'] and (self.step(args[8:]), env['DASHBOARD_IMAGE']) == (step, image):
                signal.raise_signal(number)
            return result
        with patch.object(update, 'run', command), patch.object(update, 'notify') as notify, patch(
                'sys.argv', ['update', '--deploy-dir', str(self.deploy), '--image', NEW, '--retry']), contextlib.chdir(self.deploy):
            try:
                update.main()
            except Exception:
                pass
        return [call.args[2] for call in notify.call_args_list]

    def test_stop_request_during_an_update_brings_the_previous_version_back(self):
        for number, (step, image) in itertools.product(STOP_SIGNALS, (
                ('stop', OLD), ('backup', OLD), ('checkpoint', OLD), ('migrate', NEW), ('up', NEW))):
            with self.subTest(signal=number, step=step):
                self.calls.clear()
                self.assertEqual(self.stop_at(step, image, number), ['host.update.reverted'])
                self.assertEqual(self.db, 'before')
                self.assertIsNone(self.checkpoint)
                self.assert_previous_is_back()
                self.assertFalse((self.deploy / 'rejected-prod-image').exists(), 'the image is not to blame')
                after = self.calls[next(i for i, (args, used) in enumerate(self.calls) if (self.step(args), used) == (step, image)) + 1]
                self.assertEqual(after[0], ['stop', 'dashboard', 'backup'], 'the update went on')

    def stop_while_running(self, step, image, on_sigterm, seconds=20, signals=1, after=None):
        """An update that is asked to stop while a real command, which ends by itself after that many
        seconds, still runs as that step. Returns the alerts and how long it took."""
        ready, ended = self.deploy / 'ready', self.deploy / 'ended'
        ready.unlink(missing_ok=True)
        ended.unlink(missing_ok=True)
        child = ('import pathlib, signal, sys, time\n'
                 f'def end(*_):\n    pathlib.Path({str(ended)!r}).write_text("SIGTERM")\n    {on_sigterm}\n'
                 f'signal.signal(signal.SIGTERM, end)\npathlib.Path({str(ready)!r}).touch()\n'
                 f'until = time.monotonic() + {seconds}\nwhile time.monotonic() < until: time.sleep(0.05)\n')
        def interrupt():
            until = time.monotonic() + 10
            while not ready.exists() and time.monotonic() < until:
                time.sleep(0.05)
            for _ in range(signals if ready.exists() else 0):
                signal.raise_signal(signal.SIGTERM)
        real = update.run
        def command(args, env=None, limit=None):
            result = self.run_command(args, env, limit)
            if args[:2] == ['docker', 'compose'] and (self.step(args[8:]), env['DASHBOARD_IMAGE']) == (step, image) and not ready.exists() and (
                    after is None or any(self.step(earlier) == after for earlier, _ in self.calls)):
                threading.Thread(target=interrupt, daemon=True).start()
                real([sys.executable, '-c', child], env)
            return result
        self.calls.clear()
        began = time.monotonic()
        with patch.object(update, 'run', command), patch.object(update, 'notify') as notify, patch(
                'sys.argv', ['update', '--deploy-dir', str(self.deploy), '--image', NEW, '--retry']), contextlib.chdir(
                self.deploy), contextlib.suppress(Exception):
            update.main()
        return [call.args[2] for call in notify.call_args_list], time.monotonic() - began

    def test_stop_request_ends_the_running_step(self):
        for step, image in (('pull', NEW), ('backup', OLD), ('up', NEW)):
            with self.subTest(step=step), patch.object(update.os, 'write') as terminal:
                alerts, took = self.stop_while_running(step, image, 'sys.exit(1)')
                self.assertLess(took, 10)
                self.assertEqual((self.deploy / 'ended').read_text(), 'SIGTERM', 'docker must get it, to pass it on')
                self.assertIn(b'Stop requested', terminal.call_args.args[1])
                self.assertEqual(alerts, ['host.update.failed' if step == 'pull' else 'host.update.reverted'])
                self.assertEqual(self.db, 'before')
                self.assertFalse((self.deploy / 'rejected-prod-image').exists(), 'the image is not to blame')
                if step != 'pull':
                    self.assert_previous_is_back()

    def test_step_that_ignores_a_stop_request_and_its_container_are_ended(self):
        for step, alert in (('cleanup', 'host.update.failed'), ('backup', 'host.update.reverted')):
            with self.subTest(step=step):
                self.containers, self.container_filters, self.stopped_containers = 'one-off', [], []
                with patch.object(update, 'STEP_GRACE', 1, create=True):
                    alerts, took = self.stop_while_running(step, OLD, 'pass')
                self.assertLess(took, 10)
                self.assertEqual(alerts, [alert])
                # Before the recovery, which waits for the lock that the container holds.
                ended = next(i for i, (args, _) in enumerate(self.calls) if self.step(args) == step)
                self.assertEqual(self.stopped_containers, [('one-off', ended + 1)])
                labels = {args[args.index('--label') + 1] for args, _ in self.calls if '--label' in args}
                self.assertEqual(set(self.container_filters), {'label=' + label for label in labels})

    def test_container_left_by_the_rollback_or_the_last_clean_up_is_stopped(self):
        for failure, step in (('startup', 'rollback'), (None, 'cleanup')):
            with self.subTest(step=step):
                self.failure, self.stopped_containers = failure, []
                def command(args, env=None, limit=None):
                    result = self.run_command(args, env)
                    if args[:2] == ['docker', 'compose'] and self.step(args[8:]) == step and '--leftover' not in args:
                        self.containers = 'one-off'  # its docker command was killed, it goes on
                    return result
                with patch.object(update, 'run', command), patch.object(update, 'notify') as notify, patch(
                        'sys.argv', ['update', '--deploy-dir', str(self.deploy), '--image', NEW, '--retry']), contextlib.chdir(
                        self.deploy), contextlib.suppress(RuntimeError):
                    update.main()
                last = max(i for i, (args, _) in enumerate(self.calls) if self.step(args) == step)
                self.assertEqual([at for _, at in self.stopped_containers], [len(self.calls)])
                self.assertGreater(len(self.calls), last)
                self.assertNotIn('may still run', notify.call_args.args[0])
                self.state.write_text('DASHBOARD_IMAGE=' + OLD + '\n')

    def test_container_of_the_update_that_cannot_be_stopped_is_reported_in_the_outcome(self):
        for failure, alert in (('sink', 'host.update.failed'), ('startup', 'host.update.reverted')):
            with self.subTest(failure=failure):
                self.containers, self.stop_fails, sent = 'one-off', True, []
                def notify(message, settings, message_id='host.update.failed'):
                    sent.append((message_id, message, len(self.calls)))
                with patch.object(update, 'run', self.run_command), patch.object(update, 'notify', notify), patch(
                        'sys.argv', ['update', '--deploy-dir', str(self.deploy), '--image', NEW, '--retry']), contextlib.chdir(
                        self.deploy), contextlib.suppress(RuntimeError):
                    self.failure = failure
                    update.main()
                self.assertEqual([message_id for message_id, _, _ in sent], [alert])
                self.assertIn('may still run and hold the backup lock: docker ps --filter label=officerdashboard.update=', sent[0][1])
                self.assertEqual(sent[0][2], len(self.calls), 'sent after the recovery')

    def test_hung_recovery_ends_at_its_limit_and_keeps_the_marker(self):
        self.failure = 'startup'
        with patch.object(update, 'STEP_GRACE', 1, create=True), patch.object(update, 'RECOVERY_LIMIT', 2, create=True):
            alerts, took = self.stop_while_running('rollback', OLD, 'pass', signals=2)
        self.assertLess(took, 10)
        self.assertEqual(alerts, ['host.update.rollback-failed'])
        self.assertEqual(self.recovery_marker()['phase'], 'rolling-back')

    def test_version_lookup_after_the_recovery_limit_still_reports_the_rollback(self):
        self.failure = 'migrate'
        real, fake = update.run, self.run_command
        def command(args, env=None, limit=None):
            if args[:3] == ['docker', 'image', 'inspect'] and any(earlier[0] == 'up' for earlier, _ in self.calls):
                real([sys.executable, '-c', 'import time; time.sleep(2)'], env, limit)  # a slow docker
            return fake(args, env)
        with patch.object(self, 'run_command', command), patch.object(update, 'STEP_GRACE', 1), patch.object(update, 'RECOVERY_LIMIT', 2):
            alerts, _ = self.stop_while_running('cleanup', OLD, 'pass', after='checkpoint')
        self.assertEqual(alerts, ['host.update.reverted'])

    def test_failed_success_alert_does_not_undo_the_update(self):
        def notify(message, *_):
            if 'succeeded' in message:
                raise UnicodeDecodeError('utf-8', b'\xff', 0, 1, 'invalid start byte')
        with patch.object(update, 'run', self.run_command), patch.object(update, 'notify', notify), patch(
                'sys.argv', ['update', '--deploy-dir', str(self.deploy), '--image', NEW]), contextlib.chdir(
                self.deploy), contextlib.suppress(UnicodeDecodeError):
            update.main()
        self.assertEqual(update.dotenv(self.state)['DASHBOARD_IMAGE'], NEW)
        self.assertEqual(self.db, 'migrated')
        self.assertNotIn('rollback', [self.step(args) for args, _ in self.calls])

    def test_webhook_file_that_is_not_text_is_a_failed_delivery(self):
        (self.deploy / 'secrets/app').mkdir(parents=True, exist_ok=True)
        (self.deploy / 'secrets/app/webhook').write_bytes(b'\xff\xfe')
        with contextlib.chdir(self.deploy), patch.object(update, 'discord_enabled', return_value=True):
            self.assertIsNone(update.notify('x', {'DISCORD_WEBHOOK_URL_FILE': '/run/secrets/app/webhook'}))

    def test_stop_request_does_not_end_a_running_command_of_the_recovery(self):
        self.failure = 'startup'
        alerts, took = self.stop_while_running('rollback', OLD, 'sys.exit(1)', seconds=3)
        self.assertGreater(took, 3)
        self.assertFalse((self.deploy / 'ended').exists())
        self.assertEqual(alerts, ['host.update.reverted'])
        self.assert_previous_is_back()

    def test_stop_request_before_anything_stops_ends_the_update_there(self):
        for number, (step, image) in itertools.product(STOP_SIGNALS, (('pull', NEW), ('sink-check', OLD), ('cleanup', OLD))):
            with self.subTest(signal=number, step=step):
                self.calls.clear()
                self.assertEqual(self.stop_at(step, image, number), ['host.update.failed'])
                self.assertEqual(self.step(self.calls[-1][0]), step)
                self.assertNotIn('stop', [args[0] for args, _ in self.calls])
                self.assertFalse((self.deploy / 'update-recovery-required.json').exists())

    def test_second_signal_does_not_lose_the_alert(self):
        sent = []
        def notify(*args):
            signal.raise_signal(signal.SIGINT)
            sent.append(args[2])
        def command(args, env=None, limit=None):
            if args[8:9] == ['pull']:
                signal.raise_signal(signal.SIGINT)
            return self.run_command(args, env)
        with patch.object(update, 'run', command), patch.object(update, 'notify', notify), patch(
                'sys.argv', ['update', '--deploy-dir', str(self.deploy), '--image', NEW]), contextlib.chdir(
                self.deploy), contextlib.suppress(Exception):
            update.main()
        self.assertEqual(sent, ['host.update.failed'])

    def test_signal_ignored_for_the_updater_stays_ignored(self):
        signal.signal(signal.SIGHUP, signal.SIG_IGN)  # nohup scripts/update --retry
        self.assertEqual(self.stop_at('migrate', NEW, signal.SIGHUP), ['host.update.success'])

    def test_commands_do_not_get_the_signals_of_the_terminal(self):
        # Ctrl-C would otherwise end the docker command of a recovery that ignores it.
        with patch.object(subprocess, 'Popen', side_effect=OSError) as started, self.assertRaises(OSError):
            update.run(['docker', 'version'])
        self.assertIs(started.call_args.kwargs['start_new_session'], True)
        self.assertEqual(started.call_args.kwargs['stdin'], subprocess.DEVNULL)

    def test_command_result_is_returned_or_raised_with_its_diagnostics(self):
        self.assertEqual(update.run([sys.executable, '-c', 'print(" out ")']), 'out')
        with self.assertRaises(subprocess.CalledProcessError) as failed:
            update.run([sys.executable, '-c', 'import sys; sys.exit("why")'])
        self.assertEqual(failed.exception.stderr.strip(), 'why')

    def test_closed_terminal_breaks_neither_the_recovery_nor_the_commit(self):
        closed = types.SimpleNamespace(write=unittest.mock.Mock(side_effect=OSError(5, 'Input/output error')), flush=lambda: None)
        for failure, result, pinned in (('startup', 'host.update.reverted', OLD), (None, 'host.update.success', NEW)):
            with self.subTest(failure=failure):
                self.calls.clear()
                self.failure = failure
                with patch.object(update, 'run', self.run_command), patch.object(update, 'discord_enabled', return_value=False) as sent, patch(
                        'sys.argv', ['update', '--deploy-dir', str(self.deploy), '--image', NEW, '--retry']), contextlib.chdir(
                        self.deploy), contextlib.redirect_stdout(closed), contextlib.redirect_stderr(closed), contextlib.suppress(Exception):
                    update.main()
                self.assertEqual([call.args[0] for call in sent.call_args_list], [result])
                self.assertEqual(update.dotenv(self.state)['DASHBOARD_IMAGE'], pinned)
                self.assertFalse((self.deploy / 'update-recovery-required.json').exists())

    def test_stop_request_does_not_interrupt_a_rollback(self):
        for number, step in itertools.product(STOP_SIGNALS, ('stop', 'rollback', 'up', 'healthcheck', 'cleanup')):
            with self.subTest(signal=number, step=step):
                self.calls.clear()
                self.failure = 'startup'
                def command(args, env=None, limit=None):
                    result = self.run_command(args, env)
                    if self.db == 'migrated' or any(call[0][0] == 'up' for call in self.calls):
                        if args[:2] == ['docker', 'compose'] and self.step(args[8:]) == step:
                            signal.raise_signal(number)
                    return result
                with patch.object(update, 'run', command), patch.object(update, 'notify') as notify, patch(
                        'sys.argv', ['update', '--deploy-dir', str(self.deploy), '--image', NEW, '--retry']), contextlib.chdir(
                        self.deploy), self.assertRaisesRegex(RuntimeError, 'candidate startup failed'):
                    update.main()
                self.assertEqual(notify.call_args.args[2], 'host.update.reverted')
                self.assertEqual(self.db, 'before')
                self.assert_previous_is_back()

    def test_stop_request_at_the_commit_does_not_undo_it(self):
        def command(args, env=None, limit=None):
            result = self.run_command(args, env)
            if args[-1] == 'healthcheck' or args[-1] == 'backup' and args[8] == 'up' or args[-1].startswith('--transaction=') and 'cleanup' in args:
                for number in STOP_SIGNALS:
                    signal.raise_signal(number)
            return result
        with patch.object(update, 'run', command), patch.object(update, 'notify') as notify, patch(
                'sys.argv', ['update', '--deploy-dir', str(self.deploy), '--image', NEW]), contextlib.chdir(self.deploy):
            update.main()
        self.assertEqual([call.args[2] for call in notify.call_args_list], ['host.update.success'])
        self.assertEqual(update.dotenv(self.state)['DASHBOARD_IMAGE'], NEW)
        self.assertIsNone(self.checkpoint)

    def test_service_leaves_time_for_the_rollback_and_signals_only_the_updater(self):
        unit = (ROOT / 'server/deploy/officer-dashboard-update.service').read_text()
        self.assertIn('\nKillMode=mixed\n', unit)
        self.assertIn('\nTimeoutStopSec=15min\n', unit)

    def recovery_marker(self):
        return json.loads((self.deploy / 'update-recovery-required.json').read_text())

    def test_checkpoint_and_rollback_belong_to_the_transaction_in_the_marker(self):
        seen = []
        def command(args, env=None, limit=None):
            for name in ('checkpoint', 'rollback'):
                if name in args[8:]:
                    option = [arg for arg in args if arg.startswith('--transaction=')]
                    self.assertEqual(option, ['--transaction=' + self.recovery_marker()['transaction']], name)
                    seen.append((name, option[0]))
            return self.run_command(args, env)
        for _ in range(2):
            self.failure = 'startup'
            with patch.object(update, 'run', command), patch.object(update, 'notify'), patch(
                    'sys.argv', ['update', '--deploy-dir', str(self.deploy), '--image', NEW, '--retry']), contextlib.chdir(
                    self.deploy), self.assertRaisesRegex(RuntimeError, 'candidate startup failed'):
                update.main()
        self.assertEqual([name for name, _ in seen], ['checkpoint', 'rollback'] * 2)
        self.assertRegex(seen[0][1], r'^--transaction=[a-f0-9]{32}$')
        self.assertNotEqual(seen[0][1], seen[2][1])

    def maintenance_images(self):
        """The image each backup-tool command ran with, in order."""
        return [(next(arg for arg in reversed(args) if not arg.startswith('--')), image)
                for args, image in self.calls if args[0] == 'run' and '/app/dashboard-backup' in args]

    def test_first_update_from_an_unsafe_image_uses_the_candidates_checkpoint_tool(self):
        self.safe_checkpoint[OLD] = ''
        self.checkpoint = 'stale'
        self.failure = 'startup'
        with self.assertRaisesRegex(RuntimeError, 'candidate startup failed'):
            self.poll()
        self.assertEqual(self.maintenance_images(), [
            ('sink-check', NEW), ('cleanup', NEW), ('backup', OLD), ('checkpoint', NEW), ('rollback', NEW), ('cleanup', NEW)])
        self.assertEqual(self.db, 'before')

    def test_installed_image_with_the_fix_keeps_its_own_checkpoint_tool(self):
        for candidate in ('1', ''):  # '' is an older release approved on purpose
            with self.subTest(candidate=candidate):
                self.safe_checkpoint[NEW] = candidate
                self.state.write_text('DASHBOARD_IMAGE=' + OLD + '\n')
                self.calls.clear()
                self.poll()
                self.assertEqual(self.maintenance_images(), [
                    ('sink-check', OLD), ('cleanup', OLD), ('backup', OLD), ('checkpoint', OLD), ('cleanup', OLD)])

    def test_marker_names_the_image_to_recover_with(self):
        for previous, expected in (('', NEW), ('1', OLD)):
            with self.subTest(previous=previous):
                self.safe_checkpoint[OLD] = previous
                self.lose_power(lambda args, env: args[:1] == ['stop'])
                self.assertEqual(self.recovery_marker()['maintenance'], expected)
                (self.deploy / 'update-recovery-required.json').unlink()

    def test_update_stops_nothing_when_neither_image_has_a_safe_checkpoint(self):
        self.safe_checkpoint = {OLD: '', NEW: '<no value>'}
        with self.assertRaisesRegex(RuntimeError, 'Nothing was stopped'):
            self.poll()
        self.assertEqual([args[0] for args, _ in self.calls], ['config', 'pull'])
        self.assertFalse((self.deploy / 'update-recovery-required.json').exists())
        self.assertIn(OLD, self.state.read_text())
        message, = self.alerts
        self.assertIn('not started', message)
        self.assertIn('newer than 1.1.0', message)  # 1.1.0 saves a checkpoint safely, but its cleanup trusts any ID

    def test_release_image_carries_the_label_the_updater_looks_for(self):
        dockerfile = (ROOT / 'server/Dockerfile').read_text()
        runtime = dockerfile[dockerfile.index(' AS runtime\n'):]
        self.assertIn('LABEL ' + update.SAFE_CHECKPOINT + '="' + update.CHECKPOINT_VERSION + '"\n', runtime)
        tool = sidecar_source()
        self.assertIn('const checkpointVersion = "' + update.CHECKPOINT_VERSION + '"', tool)

    def lose_power(self, at):
        def command(args, env=None, limit=None):
            if at(args[8:], env):
                raise KeyboardInterrupt  # not an Exception: the script gets no chance to recover
            return self.run_command(args, env)
        with patch.object(update, 'run', command), patch.object(update, 'notify'), patch(
                'sys.argv', ['update', '--deploy-dir', str(self.deploy), '--image', NEW]), contextlib.chdir(
                self.deploy), self.assertRaises(KeyboardInterrupt):
            update.main()

    def test_marker_says_the_original_database_is_ready_before_the_previous_app_restarts(self):
        # From here on the previous app accepts writes that a second restore would discard.
        for failure in ('backup', 'migrate', 'startup'):
            with self.subTest(failure=failure):
                self.db, self.checkpoint, self.failure = 'before', None, failure
                self.lose_power(lambda args, env: args[:1] == ['up'] and env['DASHBOARD_IMAGE'] == OLD)
                self.assertEqual(self.db, 'before')
                self.assertEqual(self.recovery_marker()['phase'], 'original-ready')
                (self.deploy / 'update-recovery-required.json').unlink()

    def test_marker_does_not_claim_the_original_database_before_it_is_restored(self):
        self.failure = 'startup'
        self.lose_power(lambda args, env: 'rollback' in args)
        self.assertEqual(self.db, 'migrated')
        self.assertEqual(self.checkpoint, 'before')
        self.assertEqual(self.recovery_marker()['phase'], 'rolling-back')

    def test_marker_says_when_the_candidate_may_have_changed_the_live_database(self):
        self.lose_power(lambda args, env: 'migrate' in args)
        self.assertEqual(self.recovery_marker()['phase'], 'started')
        (self.deploy / 'update-recovery-required.json').unlink()
        self.lose_power(lambda args, env: args[:1] == ['up'])
        self.assertEqual(self.recovery_marker()['phase'], 'candidate-started')

    def test_checkpoint_lost_after_the_candidate_ran_is_a_failed_recovery(self):
        # Something removed the checkpoint between two commands of this update.
        self.failure = 'startup'
        def command(args, env=None, limit=None):
            if args[8:9] == ['up'] and env['DASHBOARD_IMAGE'] == NEW:
                self.checkpoint = None
            return self.run_command(args, env)
        with patch.object(update, 'run', command), patch.object(update, 'notify') as notify, patch(
                'sys.argv', ['update', '--deploy-dir', str(self.deploy), '--image', NEW]), contextlib.chdir(
                self.deploy), self.assertRaisesRegex(RuntimeError, 'no checkpoint'):
            update.main()
        self.assertIn('rollback FAILED', notify.call_args.args[0])
        self.assertEqual(self.recovery_marker()['phase'], 'rolling-back')
        self.assertNotIn(['up', '-d', '--no-deps', 'dashboard', 'backup'], [args for args, _ in self.calls],
                         'the previous version was started on a migrated database')

    def recovery_steps(self):
        steps = (ROOT / 'docs/deploy/upgrade-existing.md').read_text(encoding='utf-8')
        return steps[steps.index('## Interrupted update recovery'):steps.index('Complete the [live Free-plan CPU')]

    def recovery_decision(self, phase, pin):
        """What the table tells an operator to do: the first row whose condition holds."""
        for line in self.recovery_steps().splitlines():
            cells = [cell.strip() for cell in line.split('|')]
            if len(cells) != 4 or cells[1].startswith(('What you find', '---')):
                continue
            condition = cells[1]
            named = re.search(r'`phase` is `([a-z-]+)`', condition)
            pinned = re.search(r'pins the (candidate|previous image)', condition)
            if 'no `phase`' in condition and phase is not None:
                continue
            if named and named[1] != phase:
                continue
            if pinned and pinned[1].split()[0] != pin:
                continue
            return cells[2]
        self.fail(f'the recovery steps do not cover phase {phase} with the {pin} image pinned')

    def test_recovery_table_decides_correctly_for_every_phase_and_pin(self):
        source = (ROOT / 'scripts/update').read_text(encoding='utf-8')
        self.assertEqual(set(re.findall(r"enter\('([a-z-]+)'\)", source)),
                         {'started', 'candidate-started', 'rolling-back', 'original-ready'})
        for pin in ('previous', 'candidate'):
            # 1.0.0 could pin the candidate and still put the original database back.
            self.assertIn('#markers-from-100-and-older', self.recovery_decision(None, pin))
            self.assertIn('Do not restore', self.recovery_decision('original-ready', pin))
            self.assertIn('previous image', self.recovery_decision('original-ready', pin))
            self.assertIn('Run the rollback', self.recovery_decision('rolling-back', pin))
            self.assertIn('previous image', self.recovery_decision('started', pin))
            self.assertIn('Do not restore', self.recovery_decision('started', pin))
        self.assertIn('run the rollback', self.recovery_decision('candidate-started', 'previous'))
        steps = self.recovery_steps()
        self.assertLess(steps.index('`"restored":true`'), steps.index('it was live. Do not restore'), 'a finished restore comes first')
        self.assertLess(steps.index('it was live. Do not restore'), steps.index('compare the databases'))
        self.assertIn('keep the candidate', self.recovery_decision('candidate-started', 'candidate'))

    def operator(self, *arguments):
        """Runs scripts/update as an operator does; returns its exit status and output."""
        out, err, status = io.StringIO(), io.StringIO(), 0
        with patch.object(update, 'run', self.run_command), patch.object(update, 'notify') as notify, patch(
                'sys.argv', ['update', '--deploy-dir', str(self.deploy), *arguments]), contextlib.chdir(
                self.deploy), contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            try:
                update.main()
            except SystemExit as stopped:
                status = stopped.code
        notify.assert_not_called()
        return status, out.getvalue() + err.getvalue()

    def test_manual_restore_is_recorded_before_the_previous_app_can_write(self):
        marker = self.deploy / 'update-recovery-required.json'
        for phase in ('candidate-started', 'rolling-back', None):
            with self.subTest(phase=phase):
                before = {'previous': OLD, 'candidate': NEW, 'transaction': 'c' * 32, 'maintenance': NEW}
                if phase is None:  # as 1.0.0 wrote it
                    before = {'previous': OLD, 'candidate': NEW}
                marker.write_text(json.dumps(dict(before, phase=phase) if phase else before) + '\n')
                self.assertEqual(self.operator('--mark-original-ready')[0], 0)
                self.assertEqual(self.recovery_marker(), dict(before, phase='original-ready'))
                # Interrupted after cleanup removed the checkpoint, with new writes in the live
                # database: the steps must not lead back to a restore.
                self.assertIn('Do not restore', self.recovery_decision(self.recovery_marker()['phase'], 'previous'))
                self.assertEqual(self.operator('--mark-original-ready')[0], 0, 'safe to repeat')
        self.assertEqual(self.calls, [], 'the command only writes the marker')

    def follow_recovery_steps(self):
        """Steps 3 to 6 for a failed update, up to a crash just before the marker is removed."""
        phase = self.recovery_marker().get('phase')
        if 'run the rollback' in self.recovery_decision(phase, 'previous').lower():
            if self.checkpoint is None:
                self.db = 'before'  # restored off-box
            else:
                self.run_command([''] * 8 + ['run', 'rollback'], {'DASHBOARD_IMAGE': OLD})
            self.assertEqual(self.operator('--mark-original-ready')[0], 0)
        self.db += ' + new write'  # the previous app runs
        self.run_command([''] * 8 + ['run', 'cleanup'], {'DASHBOARD_IMAGE': OLD})

    def test_recovery_interrupted_after_cleanup_keeps_new_writes(self):
        for checkpoint in ('before', None):
            with self.subTest(checkpoint=checkpoint):
                self.db, self.checkpoint = 'before', None
                self.failure, self.rollback_failure = 'startup', True
                with self.assertRaises(RuntimeError):
                    self.poll()
                self.assertEqual((self.db, self.checkpoint), ('migrated', 'before'))
                self.checkpoint = checkpoint
                self.follow_recovery_steps()
                self.assertIsNone(self.checkpoint)
                self.follow_recovery_steps()
                self.assertEqual(self.db, 'before + new write + new write')
                with self.assertRaisesRegex(RuntimeError, 'operator recovery'):
                    self.poll()
                (self.deploy / 'update-recovery-required.json').unlink()

    def legacy_comparison(self, live, saved, *tables):
        """Runs the comparison script of the steps for a 1.0.0 marker on copies of two databases."""
        legacy = self.recovery_steps().split('### Markers from 1.0.0 and older')[1]
        script = textwrap.dedent(re.search(r"python3 - <<'PY'\n(.*?)\n *PY\n", legacy, re.S)[1])
        with tempfile.TemporaryDirectory(dir=os.environ.get('PANE_SCRATCH_DIR')) as folder:
            for name, files in (('dashboard.db', live), ('.update-before.db', saved)):
                for suffix, data in files.items():
                    Path(folder, name + suffix).write_bytes(data)
            return subprocess.run([sys.executable, '-', *tables], input=script, cwd=folder, check=True, text=True, capture_output=True).stdout

    def legacy_decision(self, live, saved):
        """The first row that matches what the comparison prints."""
        printed = self.legacy_comparison(live, saved)
        holds = {
            '`dashboard.db` is not usable': 'dashboard.db is not usable' in printed,
            'The checkpoint is not usable': '.update-before.db is not usable' in printed,
            'The two databases hold the same data': 'The two databases hold the same data' in printed,
            'Any table is listed': bool(re.search(r'^\w+: \d+ only in dashboard.db, \d+ only in .update-before.db$', printed, re.M)),
        }
        legacy = self.recovery_steps().split('### Markers from 1.0.0 and older')[1]
        rows = [[cell.strip() for cell in line.split('|')] for line in legacy.splitlines() if line.lstrip().startswith('| ')]
        rows = [row for row in rows if not row[1].startswith(('What you find', '---'))]
        self.assertEqual({row[1] for row in rows}, set(holds))
        return next(row[2] for row in rows if holds[row[1]])

    def test_legacy_steps_keep_the_live_database_only_when_nothing_differs(self):
        path = self.deploy / 'source.db'
        db = sqlite3.connect(path, isolation_level=None)
        self.addCleanup(db.close)
        db.execute('PRAGMA journal_mode=WAL')
        for table in ('schema_migrations (name TEXT)', 'audit_log (id TEXT)', 'sessions (id TEXT PRIMARY KEY, user_id TEXT)', 'users (id TEXT)'):
            db.execute('CREATE TABLE ' + table)
        db.execute("INSERT INTO schema_migrations VALUES ('0000_init.sql')")
        db.execute("INSERT INTO audit_log VALUES ('old')")
        db.execute("INSERT INTO users VALUES ('member')")
        db.execute("INSERT INTO sessions VALUES ('signed-out', 'member')")
        db.execute('PRAGMA wal_checkpoint(TRUNCATE)')

        def files():
            return {'': path.read_bytes(), '-wal': Path(str(path) + '-wal').read_bytes()}

        # A sign-out leaves no audit entry, and here only the WAL has it.
        db.execute("DELETE FROM sessions WHERE id = 'signed-out'")
        live = files()
        with contextlib.closing(sqlite3.connect(self.deploy / 'saved.db')) as copy:
            db.backup(copy)
        saved = {'': (self.deploy / 'saved.db').read_bytes()}
        self.assertIn('Keep it', self.legacy_decision(live, saved))

        # 1.0.0 removes the live WAL before it copies the checkpoint back. Interrupted there, the
        # live database is intact, but the session that was signed out works again.
        lost = {'': live['']}
        self.assertIn('Do not start', self.legacy_decision(lost, saved))
        self.assertEqual(self.legacy_comparison(lost, saved), 'sessions: 1 only in dashboard.db, 0 only in .update-before.db\n')
        self.assertIn("only in dashboard.db: {'id': 'signed-out', 'user_id': 'member'}", self.legacy_comparison(lost, saved, 'sessions'))

        # Writes since the checkpoint are not proof that nothing before it was lost.
        db.execute("INSERT INTO sessions VALUES ('newer', 'member')")
        self.assertIn('Do not start', self.legacy_decision(files(), saved))
        db.execute("INSERT INTO audit_log VALUES ('newer')")
        self.assertIn('Do not start', self.legacy_decision(files(), saved))

        # A candidate's new column does not make every row of its table differ.
        db.execute("INSERT INTO schema_migrations VALUES ('0001_next.sql')")
        db.execute('ALTER TABLE users ADD COLUMN pronouns TEXT')
        self.assertIn('Do not start', self.legacy_decision(files(), saved))
        self.assertNotIn('users:', self.legacy_comparison(files(), saved))

        for unusable in ({}, {'': b''}, {'': b'not a database' * 100}):
            self.assertIn('newest D1 snapshot', self.legacy_decision(live, unusable))
            self.assertIn('off-box', self.legacy_decision(unusable, saved))

    def test_marking_the_original_database_is_refused_when_it_cannot_be_true(self):
        marker = self.deploy / 'update-recovery-required.json'
        status, output = self.operator('--mark-original-ready')
        self.assertNotEqual(status, 0)
        self.assertIn('no interrupted update', output)
        self.assertFalse(marker.exists())
        committed = json.dumps({'previous': OLD, 'candidate': NEW, 'transaction': 'c' * 32, 'phase': 'candidate-started'})
        marker.write_text(committed)
        self.state.write_text('DASHBOARD_IMAGE=' + NEW + '\n')
        status, output = self.operator('--mark-original-ready')
        self.assertNotEqual(status, 0)
        self.assertIn('was committed', output)
        self.assertEqual(marker.read_text(), committed)

    def test_marking_the_original_database_fails_when_it_is_not_on_disk(self):
        marker = self.deploy / 'update-recovery-required.json'
        marker.write_text(json.dumps({'previous': OLD, 'candidate': NEW, 'phase': 'rolling-back'}))
        with patch.object(update.persist.__globals__['os'], 'fsync', side_effect=OSError('disk failure')), self.assertRaises(OSError):
            self.operator('--mark-original-ready')

    def test_operator_can_check_an_image_exactly_as_the_updater_does(self):
        self.assertEqual(self.operator('--check-image', NEW)[0], 0)
        probe, = self.probes
        self.assertEqual(probe[-2:], [NEW, 'checkpoint-version'])
        self.assertEqual(probe[probe.index('--network') + 1], 'none')
        for label, answer, reason in (('1', None, 'does not match its label'), ('', '1', 'no safe backup tool'), (None, '1', 'could not be inspected')):
            with self.subTest(reason=reason):
                self.safe_checkpoint[NEW], self.checkpoint_version[NEW] = label, answer
                status, output = self.operator('--check-image', NEW)
                self.assertNotEqual(status, 0)
                self.assertIn(reason, output)
        status, output = self.operator('--check-image', 'example/dashboard:latest')
        self.assertNotEqual(status, 0)
        self.assertIn('digest', output)
        self.assertEqual(self.calls, [], 'the data volume is never mounted')

    def test_recovery_steps_use_the_commands_that_make_them_safe(self):
        steps = self.recovery_steps()
        current, legacy = steps.split('### Markers from 1.0.0 and older')
        self.assertLess(current.index('backup rollback --transaction'), current.index('--mark-original-ready'))
        self.assertLess(current.index('--mark-original-ready'), current.index('**Start** the chosen'))
        self.assertIn("--check-image '<image@sha256:digest>'", legacy)
        self.assertIn('--mark-original-ready', legacy)
        self.assertNotIn('docker image inspect', legacy, 'a label alone proves nothing')

    def test_unreadable_installed_image_is_not_taken_for_an_old_one(self):
        self.safe_checkpoint[OLD] = None
        with self.assertRaisesRegex(RuntimeError, 'could not be inspected'):
            self.poll()
        self.assertEqual([args[0] for args, _ in self.calls], ['config', 'pull'])
        self.assertFalse((self.deploy / 'update-recovery-required.json').exists())

    def test_labelled_image_with_an_old_binary_stops_the_update_before_anything_else(self):
        for old, new, label in ((None, '1', '1'), ('', '1', '1'), ('1', None, '')):
            with self.subTest(old=old, new=new):
                self.safe_checkpoint[OLD] = label
                self.checkpoint_version = {OLD: old, NEW: new}
                self.calls.clear()
                with self.assertRaisesRegex(RuntimeError, 'does not match its label'):
                    self.poll()
                self.assertEqual([args[0] for args, _ in self.calls], ['config', 'pull'])
                self.assertFalse((self.deploy / 'update-recovery-required.json').exists())

    def test_binary_is_asked_without_data_secrets_or_network(self):
        self.safe_checkpoint[OLD] = ''  # an unlabelled binary is never run
        self.poll()
        self.assertEqual([probe[-2:] for probe in self.probes], [[NEW, 'checkpoint-version'], [NEW, 'update-tool-version']])
        for probe in self.probes:
            self.assertEqual(probe[probe.index('--network') + 1], 'none')
            self.assertIn('--pull=never', probe)
            self.assertFalse({'-v', '--volume', '--mount', '-e', '--env', '--env-file'} & set(probe))

    def test_cleanup_says_what_it_may_remove(self):
        self.poll()
        options = [args[-1] for args, _ in self.calls if 'cleanup' in args]
        self.assertEqual(options[0], '--leftover')
        self.assertRegex(options[1], r'^--transaction=[a-f0-9]{32}$')
        self.assertEqual(len(options), 2)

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
        self.managed_source = self.deploy / 'secrets' / 'app-managed'
        (self.deploy / 'secrets' / 'app').mkdir(parents=True)
        (self.deploy / 'secrets' / 'app' / 'discord-client-secret').write_text('kept')
        owners = []
        def fchown(fd, uid, gid):
            owners.append((Path(os.readlink('/proc/self/fd/%d' % fd)).name, uid, gid))
        with patch.object(update.os, 'fchown', fchown), patch.object(update.os, 'chown', side_effect=AssertionError('chown by name')):
            self.poll()
        managed = self.deploy / 'secrets' / 'app-managed'
        self.assertTrue(managed.is_dir())
        self.assertEqual(managed.stat().st_mode & 0o777, 0o700)
        self.assertEqual(owners, [('app-managed', 10001, 10001)])
        self.assertEqual((self.deploy / 'secrets' / 'app' / 'discord-client-secret').read_text(), 'kept')
        self.assertEqual(sorted(p.name for p in (self.deploy / 'secrets').iterdir()), ['app', 'app-managed'])
        # The directory is checked, from Compose's own resolved view, before anything else.
        self.assertEqual([c[0][0] for c in self.calls[:2]], ['config', 'pull'])
        self.assertIn(NEW, self.state.read_text())

    def test_update_checks_the_source_compose_resolves_not_a_pattern(self):
        # A customized compose file whose bind source is a variable: the literal
        # "secrets/app-managed" appears nowhere in it, yet Compose mounts this directory.
        (self.deploy / 'compose.cloudflare.yml').write_text('        source: ${MANAGED_SECRETS_SOURCE}\n')
        (self.deploy / 'keys').mkdir()
        (self.deploy / 'keys' / 'managed').symlink_to(self.deploy / 'nowhere')
        self.managed_source = self.deploy / 'keys' / 'managed'
        self.assertIn('symbolic link', self.assert_refused_before_stopping('interpolated source'))

    def test_update_leaves_an_existing_managed_directory_and_older_compose_files_alone(self):
        (self.deploy / 'secrets' / 'app-managed').mkdir(parents=True)
        (self.deploy / 'secrets' / 'app-managed').chmod(0o750)
        self.managed_source = self.deploy / 'secrets' / 'app-managed'
        with patch.object(update.os, 'fchown', side_effect=AssertionError('must not chown')):
            self.poll()
        self.assertEqual((self.deploy / 'secrets' / 'app-managed').stat().st_mode & 0o777, 0o750)
        # A compose file without the writable directory: nothing to check or make.
        self.managed_source = None
        update.ensure_managed_dir(self.compose_config())

    def assert_refused_before_stopping(self, reason, fix='scripts/setup host --yes'):
        with self.assertRaises(update.ManagedDirError) as raised:
            self.poll()
        # Nothing was pulled, stopped or started (only the configuration was read), and the
        # running image stays pinned.
        self.assertEqual([c[0][0] for c in self.calls], ['config'], reason)
        self.assertIn(OLD, self.state.read_text())
        self.assertFalse((self.deploy / 'update-recovery-required.json').exists())
        self.assertIn(fix, str(raised.exception))
        self.assertIn('Nothing was stopped', str(raised.exception))
        self.assertTrue(any(fix in m for m in self.alerts), self.alerts)
        return str(raised.exception)

    def test_update_refuses_a_dangling_managed_directory_symlink(self):
        (self.deploy / 'secrets').mkdir()
        (self.deploy / 'secrets' / 'app-managed').symlink_to(self.deploy / 'secrets' / 'gone')
        self.managed_source = self.deploy / 'secrets' / 'app-managed'
        self.assertIn('symbolic link', self.assert_refused_before_stopping('dangling symlink'))

    def test_update_refuses_a_symlink_to_the_read_only_secrets(self):
        (self.deploy / 'secrets' / 'app').mkdir(parents=True)
        (self.deploy / 'secrets' / 'app-managed').symlink_to('app')
        self.managed_source = self.deploy / 'secrets' / 'app-managed'
        self.assertIn('symbolic link', self.assert_refused_before_stopping('symlink to secrets/app'))
        self.assertTrue((self.deploy / 'secrets' / 'app-managed').is_symlink(), 'the symlink was changed')

    def test_update_refuses_a_source_that_is_also_mounted_read_only(self):
        (self.deploy / 'secrets' / 'app').mkdir(parents=True)
        self.managed_source = self.deploy / 'secrets' / 'app'
        self.assertIn('also mounted read-only', self.assert_refused_before_stopping('read-only source'))

    def test_update_refuses_a_file_in_place_of_the_managed_directory(self):
        (self.deploy / 'secrets').mkdir()
        (self.deploy / 'secrets' / 'app-managed').write_text('not a directory')
        self.managed_source = self.deploy / 'secrets' / 'app-managed'
        self.assert_refused_before_stopping('regular file')

    def test_update_stops_nothing_when_the_managed_directory_cannot_be_created(self):
        (self.deploy / 'secrets').mkdir()
        self.managed_source = self.deploy / 'secrets' / 'app-managed'
        def denied(path, mode=0o777):
            raise PermissionError(13, 'Permission denied', str(path))
        with patch.object(update.os, 'mkdir', denied):
            self.assert_refused_before_stopping('mkdir denied')
        self.assertFalse((self.deploy / 'secrets' / 'app-managed').exists())

    def test_update_stops_nothing_without_a_secrets_directory(self):
        self.managed_source = self.deploy / 'secrets' / 'app-managed'
        self.assert_refused_before_stopping('no secrets directory')

    def test_update_refuses_when_it_cannot_inspect_the_managed_directory(self):
        # A non-root operator without search permission on the secrets parent.
        self.managed_source = self.deploy / 'secrets' / 'app-managed'
        real = os.lstat
        def lstat(path, *a, **k):
            if str(path) == str(self.managed_source):
                raise PermissionError(13, 'Permission denied', str(path))
            return real(path, *a, **k)
        with patch.object(update.os, 'lstat', lstat):
            message = self.assert_refused_before_stopping('lstat denied', fix='Run the update as root')
        self.assertIn('permission denied', message)

    def test_update_stops_nothing_when_compose_config_fails(self):
        def broken():
            raise subprocess.CalledProcessError(1, ['docker', 'compose', 'config'])
        self.compose_config = broken
        self.assert_refused_before_stopping('config failed', fix='docker compose config')

    def test_update_stops_nothing_while_a_setting_has_only_its_old_name(self):
        source = (ROOT / 'server/cmd/dashboard/secret_files.go').read_text()
        for old, new in update.RENAMED.items():
            with self.subTest(old=old):
                self.assertIn(f'"{old}", ', source)  # the server refuses the same names
                self.calls, self.alerts, self.environment = [], [], {old: 'private-value', new: ' '}
                (self.deploy / '.update.lock').unlink(missing_ok=True)
                with self.assertRaises(update.RenamedSettingError):
                    self.poll()
                self.assertEqual([args[0] for args, _ in self.calls], ['config'])
                self.assertIn(OLD, self.state.read_text())
                self.assertEqual(self.alerts, [f'Production update not started: {old} is now named {new}. '
                                               'Rename it in dashboard.env and keep the value. Nothing was stopped.'])
        # Renamed, both set, or an old name without a value: the update goes on.
        for environment in ({new: 'x' for new in update.RENAMED.values()}, {name: 'x' for pair in update.RENAMED.items() for name in pair},
                            dict.fromkeys(update.RENAMED, ''), dict.fromkeys(update.RENAMED)):
            self.state.write_text('DASHBOARD_IMAGE=' + OLD + '\n')
            self.environment = environment
            self.poll()
            self.assertIn(NEW, self.state.read_text())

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
            path = directory / 'source.db'
            with contextlib.closing(sqlite3.connect(path)) as db, db:
                db.execute('CREATE TABLE proof(value)')
            backup.integrity(path)
            path.write_bytes(b'not sqlite')
            with self.assertRaises(sqlite3.DatabaseError):
                backup.integrity(path)

    def drive_copy(self):
        """A downloaded ciphertext, where to restore it, and the stand-in for age that decrypts it."""
        source_db = self.root / 'source.db'
        with contextlib.closing(sqlite3.connect(source_db)) as db, db:
            db.execute('CREATE TABLE proof(value)')
            db.execute("INSERT INTO proof VALUES('present')")
        ciphertext = self.root / 'dashboard-2026-11-20.db.gz.age'
        ciphertext.write_bytes(b'drive ciphertext')
        def decrypt(args, **kwargs):
            with gzip.open(args[args.index('-o') + 1], 'wb') as output:
                output.write(source_db.read_bytes())
        return ciphertext, self.root / 'restored.db', decrypt

    def test_restore_input_decrypts_gunzips_and_places(self):
        ciphertext, target, decrypt = self.drive_copy()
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
        ciphertext, target, decrypt = self.drive_copy()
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

    def test_membership_export_is_downloaded_only_when_named(self):
        listed = [{'id': name, 'kind': kind, 'created_at': '2026-12-01T03:00:00Z', 'sha256': 'ab' * 32} for name, kind in
                  [('sql-new', 'd1-weekly'), ('database', 'daily'), ('sql-old', 'd1-weekly')]]
        class Sink:
            def list(inner):
                return listed
            def download(inner, snapshot, path):
                path.write_bytes(snapshot['id'].encode())
        with patch.object(backup, 'Sink', Sink), patch.object(backup, 'place') as place:
            for wanted, got in [('latest', 'database'), ('database', 'database'), ('d1-weekly', 'sql-new'), ('sql-old', 'sql-old')]:
                with self.subTest(wanted=wanted):
                    backup.restore(wanted, self.root / wanted, None, encrypted_only=True)
                    self.assertEqual((self.root / wanted).read_text(), got)
            for wanted in ('d1-weekly', 'sql-old'):
                with self.subTest(restore=wanted), self.assertRaisesRegex(ValueError, 'no committed snapshot matches'):
                    backup.restore(wanted, self.root / 'restored.db', 'offline-identity')
            place.assert_not_called()

    def test_restore_says_what_it_restored_and_that_the_origin_is_unproven(self):
        ciphertext, target, decrypt = self.drive_copy()
        snapshot = {'id': 'planted', 'kind': 'daily', 'created_at': '2026-12-01T03:00:00Z', 'sha256': 'ab' * 32}
        class Sink:
            def list(inner):
                return [snapshot]
            def download(inner, snapshot, path):
                path.write_bytes(b'ciphertext')
        def printed(restore, *args):
            with contextlib.redirect_stdout(io.StringIO()) as out:
                restore(*args)
            return out.getvalue()
        with patch.object(backup, 'Sink', Sink), patch.object(backup.subprocess, 'run', decrypt):
            for output in (printed(backup.restore, 'latest', target, 'offline-identity'),
                           printed(backup.restore, 'latest', self.root / 'copy.age', None, True)):
                for value in snapshot.values():
                    self.assertIn(value, output)
                self.assertIn('not who made it', output)
            self.assertIn('not who made it', printed(backup.restore_local, ciphertext, self.root / 'local.db', 'offline-identity'))


if __name__ == '__main__':
    unittest.main()
