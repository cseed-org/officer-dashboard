import { useState } from 'preact/hooks';

/** Use the server's OAuth redirect, including when the UI is opened through a proxy. */
export function GoogleRedirectURI({ uri }: { uri: string }) {
  const [message, setMessage] = useState('');
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(uri);
      setMessage('Redirect URI copied.');
    } catch {
      setMessage('Could not copy. Select and copy the URI above.');
    }
  };
  return (
    <div class="stack stack--tight" data-google-redirect>
      <p class="field-hint">Register this exact authorized redirect URI in your Google OAuth client:</p>
      <code style={{ overflowWrap: 'anywhere' }}>{uri}</code>
      <div class="action-row">
        <button type="button" class="btn btn--small" onClick={copy}>Copy redirect URI</button>
        <a href="https://github.com/cseed-org/officer-dashboard/blob/main/docs/deploy/google.md" target="_blank" rel="noopener noreferrer">Google setup guide</a>
      </div>
      <span class="field-hint" role="status">{message}</span>
    </div>
  );
}
