import { createHash, createPublicKey, randomBytes, verify } from 'node:crypto';
import { createServer, type IncomingMessage, type ServerResponse } from 'node:http';

/**
 * A stand-in for Dobby's page, which keeps Dobby's side of the sign-in (docs/integrations.md#dobbys-page):
 * without a session it sends the browser to the dashboard with a state, and it takes a code only once, for
 * the cookie that asked, and only with the dashboard's signature. Its pages have no scripts, like Dobby's.
 */
export async function fakeDobby(port: number, dashboard: string, publicKey: string) {
  const origin = `http://localhost:${port}`;
  const key = createPublicKey({ key: { kty: 'OKP', crv: 'Ed25519', x: publicKey }, format: 'jwk' });
  const sessions = new Map<string, { discordId: string; admin: boolean; /** Has to be confirmed as an admin again. */ lapsed?: boolean }>();
  /** What someone sent who had to be confirmed first. It is saved when they are back. */
  const kept = new Map<string, string>();
  const used = new Set<string>();
  const state = { /** Takes requests and never answers. */ silent: false, signIns: 0, zone: 'UTC' };
  const sha256 = (s: string) => createHash('sha256').update(s).digest('base64url');

  const page = (res: ServerResponse, status: number, body: string, headers: Record<string, string> = {}) =>
    res.writeHead(status, {
      'content-type': 'text/html; charset=utf-8', 'cache-control': 'no-store',
      'content-security-policy': `default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors ${dashboard}`, ...headers,
    }).end(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="color-scheme" content="light dark"><title>Dobby</title>
      <style>:root{color-scheme:light dark}body{margin:0;padding:16px;font:14px/1.5 system-ui;background:light-dark(#fff,#1b1b1b);color:light-dark(#222,#eee)}
      section{height:380px;border-top:1px solid #8884}</style>${body}</html>`);
  const go = (res: ServerResponse, to: string, cookies: string[]) =>
    res.writeHead(303, { location: to, 'cache-control': 'no-store', 'set-cookie': cookies.map((c) => `${c}; Path=/; HttpOnly; SameSite=Lax`) }).end();

  /** Whom the code names, or what is wrong with it. */
  const read = (code: string, asked: string) => {
    const [payload = '', signature = ''] = code.split('.');
    if (!verify(null, Buffer.from(`dobby-sign-in-v1.${payload}`), key, Buffer.from(signature, 'base64url'))) return 'signature';
    const c = JSON.parse(Buffer.from(payload, 'base64url').toString());
    const now = Date.now() / 1000;
    if (c.aud !== origin || c.state !== asked) return 'not for here';
    if (c.exp - c.iat > 60 || now > c.exp + 30 || now < c.iat - 30) return 'time';
    if (used.has(c.jti)) return 'used';
    used.add(c.jti);
    return { discordId: c.discordId as string, admin: c.admin as boolean };
  };

  /** Like Dobby's: a form saves the setting, or is kept while an admin of more than 10 minutes ago is confirmed again. */
  const settings = async (req: IncomingMessage, res: ServerResponse, who: { discordId: string; admin: boolean; lapsed?: boolean }) => {
    if (!who.admin) return page(res, 403, '<h1>Only for admins</h1>');
    if (req.method === 'POST') {
      if (req.headers.origin !== origin) return page(res, 403, "<h1>That didn't come from Dobby's page</h1>");
      let body = '';
      for await (const chunk of req) body += chunk;
      const zone = new URLSearchParams(body).get('zone') ?? '';
      if (who.lapsed) {
        kept.set(who.discordId, zone);
        return page(res, 200, '<h1>One moment</h1>', { refresh: '0;url=/settings' });
      }
      state.zone = zone;
      return go(res, '/settings?saved', []);
    }
    const saved = kept.has(who.discordId) || req.url!.endsWith('?saved');
    state.zone = kept.get(who.discordId) ?? state.zone;
    kept.delete(who.discordId);
    return page(res, 200, `<h1>Settings</h1>${saved ? `<p role="status">Saved ${state.zone.replace(/[^\w/]/g, '')}</p>` : ''}<p><a href="/recorder" target="_blank" rel="noopener">Recorder</a> <a href="/" target="_top">Take the window</a></p>
      <form method="post" action="/settings"><label>Time zone <input name="zone" value="${state.zone.replace(/[^\w/]/g, '')}"></label> <button>Save</button></form>
      <section>Weekly digest</section><p id="end">The end</p>`);
  };

  const answer = (req: IncomingMessage, res: ServerResponse) => {
    if (state.silent) return;
    const url = new URL(req.url!, origin);
    const cookies = Object.fromEntries((req.headers.cookie ?? '').split('; ').map((c) => c.split('=') as [string, string]));
    if (url.pathname === '/sign-in') {
      const asked = url.searchParams.get('state') ?? '';
      if (!cookies.fake_dobby_ask || sha256(cookies.fake_dobby_ask) !== asked) return page(res, 400, '<h1>Another browser asked</h1>');
      const error = url.searchParams.get('error');
      if (error) return page(res, 403, `<h1>Not signed in</h1><p>The dashboard said: ${error.replace(/\W/g, '')}</p>`);
      const who = read(url.searchParams.get('code') ?? '', asked);
      if (typeof who === 'string') return page(res, 400, `<h1>Wrong code: ${who}</h1>`);
      const id = randomBytes(16).toString('hex');
      sessions.set(id, who);
      state.signIns++;
      return go(res, cookies.fake_dobby_back === '/settings' ? '/settings' : '/', [`fake_dobby_session=${id}`, 'fake_dobby_ask=; Max-Age=0']);
    }
    if (!['/', '/settings', '/recorder'].includes(url.pathname)) return page(res, 404, '<h1>Not found</h1>');
    const who = sessions.get(cookies.fake_dobby_session ?? '');
    if (!who || (who.lapsed && url.pathname === '/settings' && req.method === 'GET')) {
      const nonce = randomBytes(32).toString('base64url');
      return go(res, `${dashboard}/api/dobby/sign-in?state=${sha256(nonce)}`, [`fake_dobby_ask=${nonce}`, `fake_dobby_back=${url.pathname}`]);
    }
    if (url.pathname === '/recorder') return page(res, 200, '<h1>Recorder</h1>');
    if (url.pathname === '/settings') return settings(req, res, who);
    return page(res, 200, `<h1>Dobby is running</h1><p id="who">${who.discordId}, ${who.admin ? 'admin' : 'officer'}</p>
      <p><a href="/#jobs">Jobs</a> <button>Sign out of Dobby</button></p><section>Voice</section><section id="jobs">Jobs</section><section>Reminders</section><p id="end">The end</p>`);
  };

  let server = createServer(answer);
  const listen = () => new Promise<void>((ok, fail) => server.once('error', fail).listen(port, '127.0.0.1', ok));
  const close = () => new Promise<void>((ok) => {
    server.close(() => ok());
    server.closeAllConnections();
  });
  await listen();
  return {
    origin, state, close,
    /** Everyone has to sign in again. */
    forget: () => sessions.clear(),
    /** Ten minutes later: Dobby asks the dashboard again before an admin changes anything. */
    lapse: () => sessions.forEach((who) => (who.lapsed = true)),
    async open() {
      server = createServer(answer);
      await listen();
    },
  };
}
