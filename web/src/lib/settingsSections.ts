const setupSections = new Set(['connections', 'managed-on-server', 'drive', 'backups', 'org-calendar', 'sign-in-list', 'install-steps',
  'discord-login', 'discord-bot', 'discord-webhook', 'smtp', 'cloudflare', 'd1-backups', 'bootstrap-owner', 'sealing-key']);

/**
 * The element a Settings address points at. A `#fragment` wins over a sign-in return query
 * (`?google=`, `?drive=`, `?orgGoogle=`): the query can stay in the address after the return,
 * and must not override a later in-page link.
 */
export function settingsTarget() {
  const hash = location.hash.slice(1);
  if (hash === 'org-google') return 'org-calendar';
  if (hash) return hash;
  const params = new URLSearchParams(location.search);
  if (params.has('orgGoogle')) return 'org-calendar';
  if (params.has('drive')) return 'drive';
  if (params.has('google')) return 'calendar';
  return '';
}

export function settingsSection(target: string) {
  if (setupSections.has(target) || target.startsWith('step-') || target.startsWith('connection-') || target === 'integrations') return 'advanced';
  if (target === 'dashboard') return 'advanced';
  if (target === 'club-location') return 'organization';
  return target;
}

/** An address inside Advanced that names one of its connection-manager parts, not Advanced itself. */
export function isSetupTarget(target: string) {
  return settingsSection(target) === 'advanced' && target !== 'advanced' && target !== 'dashboard';
}
