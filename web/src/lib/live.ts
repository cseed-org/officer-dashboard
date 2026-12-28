/**
 * Live typing client (docs/live-typing.md). One event stream per tab, opened when the first
 * field or view asks for presence and closed shortly after the last one goes. It reconnects
 * with backoff, rejoins its records and resends its open drafts. Nothing is stored.
 *
 * `usePresence(record, field)` gives the `presence` prop of the editor and the read-only view, which work without it too.
 */
import { useEffect, useMemo, useState } from 'preact/hooks';
import { api, ApiCallError } from './api/client';
import { addDays } from './calendar';

export interface LiveUser {
  id: string;
  name: string;
  avatarUrl: string | null;
}

export interface Peer {
  conn: string;
  user: LiveUser;
  /** Their cursor is in the field. */
  editing: boolean;
  /** Their draft, once they typed. */
  text: string | null;
  /** They just saved the field. */
  saved: boolean;
  /** When their text last changed (ms), for "typing…". */
  typedAt: number;
}

export interface Presence {
  readonly record: string;
  readonly field: string;
  /** Other people in this field. */
  peers(): Peer[];
  /** Text the record was found to hold that this tab did not save. Null after its own save. */
  lastSaved(): Saved | null;
  /** The last text this tab saved in this field (its form called `saved`). */
  ownSave(): Omit<Saved, 'user'> | null;
  /** Follow the record (joins it); returns the unsubscribe. */
  subscribe(cb: () => void): () => void;
  /** The cursor entered or left the field. */
  editing(on: boolean, text?: string): void;
  /** The draft changed; sent at most every ~300 ms. */
  typing(text: string): void;
  /**
   * The form's write of this text succeeded. Call it after the save, never on submit: peers
   * adopt it or ask before overwriting it. A no-op for create-only fields.
   */
  saved(text: string): void;
  /** The server refused a save made from an older text: read the record's, and ask about it. */
  refresh(): void;
}

export interface PresenceOptions {
  /** False for create-only fields (comments, check-ins, audit notes, outreach): a save adds an entry
   * and replaces nobody's text, so there is nothing to adopt or ask about. Peers still show. */
  overwrites?: boolean;
  /** What the page's list endpoint needs to find the record: a project's cohort, a meeting's day. */
  within?: string | null;
}

export interface Saved {
  user: LiveUser;
  text: string;
  /** Order among this tab's reads and own saves, not a time. */
  at: number;
  /** The overwrite question an editor has open about it. */
  asks?: { name: string; text: string } | null;
}

type Wire = { record?: string; conn?: string; user?: LiveUser; field?: string; editing?: boolean; text?: string; saved?: boolean };

const TYPING_MS = 300;
const HEARTBEAT_GRACE = 70_000;
const POST_TIMEOUT = 5_000;
const IDLE_CLOSE = 10_000;
const READ_RETRY = 5_000;

const byId = <T extends { id: string }>(rows: T[], id: string) => rows.find((r) => r.id === id);
/** A record as its page reads it, so the endpoint's access rules apply. */
const stored: Record<string, (id: string, within: string) => Promise<object | undefined>> = {
  event: async (id) => (await api('eventDetail', { params: { id } })).event,
  contact: async (id) => (await api('contactDetail', { params: { id } })).contact,
  design: async (id) => (await api('designRequestDetail', { params: { id } })).request,
  program: async (id) => byId((await api('programsList')).programs, id),
  project: async (id, cohort) => byId((await api('buildspaceList', { query: { cohort, archived: '1' } })).projects, id),
  note: async (id) => (await api('meetingNote', { params: { id } })).meeting,
  meeting: async (id, day) => byId((await api('orgEvents', { query: { from: addDays(day, -182), to: addDays(day, 183) } })).events, id),
};

interface Mine {
  record: string;
  field: string;
  editing: boolean;
  text: string | null;
  saved: boolean;
}

class LiveClient {
  conn: string | null = null;
  me: string | null = null;
  disabled = false;
  private ctl: AbortController | null = null;
  private retry = 0;
  private retryTimer: ReturnType<typeof setTimeout> | null = null;
  private idleTimer: ReturnType<typeof setTimeout> | null = null;
  private watchdog: ReturnType<typeof setInterval> | null = null;
  private lastSeen = 0;
  private records = new Map<string, { refs: number; within: string; membership: { joined: boolean } | null; peers: Map<string, Peer & { field: string }>; subs: Set<() => void> }>();
  private pending = new Map<string, Promise<void>>();
  private mine = new Map<string, Mine>();
  private saves = new Map<string, Saved>();
  private ownSaves = new Map<string, Omit<Saved, 'user'>>();
  /** Fields someone may save while the stream is down: read again after a reconnect. */
  private seen = new Set<string>();
  private reads = new Map<string, number>();
  private clock = 0;
  private sendTimers = new Map<string, ReturnType<typeof setTimeout>>();

  constructor(private readonly base = '/api/live') {
    if (typeof document !== 'undefined')
      document.addEventListener('visibilitychange', () => {
        if (document.visibilityState === 'visible' && !this.ctl && this.records.size && !this.disabled) this.connect(true);
      });
  }

  subscribe(record: string, cb: () => void, within = ''): () => void {
    let r = this.records.get(record);
    if (!r) {
      r = { refs: 0, within: '', membership: null, peers: new Map(), subs: new Set() };
      this.records.set(record, r);
    }
    r.refs++;
    r.within ||= within;
    r.subs.add(cb);
    if (this.idleTimer) clearTimeout(this.idleTimer), (this.idleTimer = null);
    if (this.conn && !r.membership) this.join(record);
    else if (!this.ctl && !this.retryTimer) this.connect(false);
    return () => {
      const cur = this.records.get(record);
      if (!cur) return;
      cur.subs.delete(cb);
      if (--cur.refs > 0) return;
      this.records.delete(record);
      for (const m of [this.mine, this.saves, this.ownSaves, this.seen, this.reads]) for (const k of [...m.keys()]) if (k.startsWith(record + '\n')) m.delete(k);
      if (cur.membership) this.send(record, cur.membership, { op: 'leave', record });
      if (!this.records.size) this.idleTimer = setTimeout(() => this.close(), IDLE_CLOSE);
    };
  }

  peers(record: string, field: string): Peer[] {
    const r = this.records.get(record);
    if (!r) return [];
    // One entry per person (not their own other tabs); their latest tab wins.
    const byUser = new Map<string, Peer>();
    for (const p of r.peers.values()) {
      if (p.user.id === this.me || p.field !== field) continue;
      const prev = byUser.get(p.user.id);
      if (!prev || prev.typedAt <= p.typedAt) byUser.set(p.user.id, p);
    }
    return [...byUser.values()];
  }

  lastSaved(record: string, field: string): Saved | null {
    return this.saves.get(record + '\n' + field) ?? null;
  }

  ownSave(record: string, field: string) {
    return this.ownSaves.get(record + '\n' + field) ?? null;
  }

  /** This tab saved `text`: tell peers, and let this tab's editors move their baseline. */
  markSaved(record: string, field: string, text: string) {
    const key = record + '\n' + field;
    // A question still open came during this save: which is newer is not known until the read.
    this.ownSaves.set(key, { text, at: ++this.clock, asks: this.saves.get(key)?.asks });
    this.saves.delete(key);
    this.notify(record);
    this.setMine(record, field, { text, saved: true }, 0);
    // Someone may have saved since, heard of or not: the record tells.
    if (this.records.has(record)) void this.reload(record, field);
  }

  /** Take what the record holds now. Only the newest read of a field counts. */
  async reload(record: string, field: string, user: LiveUser = { id: '', name: 'Someone', avatarUrl: null }) {
    const key = record + '\n' + field;
    const at = ++this.clock;
    this.reads.set(key, at);
    const [kind = '', id = ''] = record.split(':');
    let text: unknown;
    try {
      text = ((await stored[kind]?.(id, this.records.get(record)?.within ?? '')) as Record<string, unknown> | undefined)?.[field];
    } catch (err) {
      if (!(err instanceof ApiCallError && err.status >= 400 && err.status < 500))
        setTimeout(() => this.reads.get(key) === at && void this.reload(record, field, user), READ_RETRY);
      return;
    }
    if (this.reads.get(key) !== at || (typeof text !== 'string' && text !== null)) return;
    // Nobody saved over this tab's own text: the page may load newer text later, so keep none.
    if (!user.id && text === this.ownSaves.get(key)?.text) {
      this.ownSaves.set(key, { text, at });
      return this.notify(record);
    }
    // A question an editor has open, or left open when it closed, holds for this read too.
    this.saves.set(key, { user, text: text ?? '', at, asks: this.saves.get(key)?.asks });
    this.ownSaves.delete(key);
    this.notify(record);
  }

  setMine(record: string, field: string, patch: Partial<Mine>, delay: number) {
    const key = record + '\n' + field;
    const cur = this.mine.get(key) ?? { record, field, editing: false, text: null, saved: false };
    const next = { ...cur, ...patch };
    this.mine.set(key, next);
    const pending = this.sendTimers.get(key);
    if (delay > 0 && pending) return; // the pending send picks up the latest text
    if (pending) clearTimeout(pending);
    const send = () => {
      this.sendTimers.delete(key);
      const m = this.mine.get(key);
      const membership = this.records.get(record)?.membership;
      if (!m || !membership) return;
      this.send(record, membership, { op: 'typing', record, field, editing: m.editing, text: m.text, saved: m.saved });
      // Saved after leaving the field: once peers have the save, the draft is done with.
      if (m.saved && !m.editing) {
        this.enqueue(record, async () => {
          if (membership.joined && !this.mine.has(key)) await this.post({ op: 'typing', record, field, editing: false, saved: false });
        });
      }
      if (m.saved) m.saved = false;
      if (!m.editing && !m.saved) this.mine.delete(key);
    };
    if (delay > 0) this.sendTimers.set(key, setTimeout(send, delay));
    else send();
  }

  private notify(record: string) {
    this.records.get(record)?.subs.forEach((cb) => cb());
  }

  // A reopened record must wait for the previous subscription's leave, even on the same tab.
  private enqueue(record: string, run: () => Promise<void>) {
    const conn = this.conn;
    const next = (this.pending.get(record) ?? Promise.resolve()).then(() => {
      if (conn && this.conn === conn) return run();
    }).catch(() => { /* Keep later operations runnable after a failed update. */ });
    this.pending.set(record, next);
    void next.then(() => {
      if (this.pending.get(record) === next) this.pending.delete(record);
    });
  }

  private send(record: string, membership: { joined: boolean }, body: Record<string, unknown>) {
    this.enqueue(record, async () => {
      if (membership.joined) await this.post(body);
    });
  }

  private join(record: string) {
    const r = this.records.get(record);
    if (!r || !this.conn) return;
    const membership = { joined: false };
    r.membership = membership;
    this.enqueue(record, async () => {
      membership.joined = await this.post({ op: 'join', record });
      if (!membership.joined && r.membership === membership) r.membership = null;
      if (membership.joined) for (const key of this.seen) if (key.startsWith(record + '\n')) void this.reload(record, key.slice(record.length + 1));
    });
    // Snapshot open drafts now so edits during the join follow them in order.
    for (const m of this.mine.values())
      if (m.record === record && m.editing) this.send(record, membership, { op: 'typing', record, field: m.field, editing: true, text: m.text, saved: false });
  }

  private async post(body: Record<string, unknown>): Promise<boolean> {
    const conn = this.conn;
    if (!conn) return false;
    const controller = new AbortController();
    const deadline = setTimeout(() => controller.abort(), POST_TIMEOUT);
    try {
      const res = await fetch(this.base, {
        method: 'POST',
        signal: controller.signal,
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
        body: JSON.stringify({ conn, ...body }),
      });
      // The server forgot this tab (restart, or its stream dropped): start over.
      if (res.status === 404 && body.op !== 'join' && conn === this.conn) this.reconnect();
      if (body.op === 'join' && res.status >= 500 && conn === this.conn) this.ctl?.abort();
      return res.ok;
    } catch {
      // A lost join response leaves membership uncertain. Ending this stream triggers a fresh join.
      if (body.op === 'join' && conn === this.conn) this.ctl?.abort();
      return false;
    } finally {
      clearTimeout(deadline);
    }
  }

  private reconnect() {
    this.ctl?.abort();
    this.ctl = null;
    this.drop();
    this.connect(true);
  }

  /**
   * Forget the stream's state: peers are gone until the next hello, and saves seen before the
   * drop may be stale (the rejoin replays open drafts, not saves), except one an editor still
   * asks about.
   */
  private drop() {
    this.conn = null;
    for (const [key, s] of this.saves) if (!s.asks) this.saves.delete(key);
    this.pending.clear();
    // Anyone may save over an open draft while the stream is down.
    for (const key of this.mine.keys()) this.seen.add(key);
    for (const [rec, r] of this.records) {
      r.membership = null;
      if (r.peers.size) {
        r.peers.clear();
        this.notify(rec);
      }
    }
  }

  close() {
    this.idleTimer = null;
    if (this.records.size) return;
    this.ctl?.abort();
    this.ctl = null;
    this.conn = null;
    if (this.watchdog) clearInterval(this.watchdog), (this.watchdog = null);
  }

  private schedule() {
    if (this.retryTimer || this.disabled || !this.records.size) return;
    const wait = Math.min(30_000, 1000 * 2 ** Math.min(this.retry++, 5)) * (0.8 + Math.random() * 0.4);
    this.retryTimer = setTimeout(() => {
      this.retryTimer = null;
      this.connect(false);
    }, wait);
  }

  connect(now: boolean) {
    if (this.disabled || this.ctl || !this.records.size || typeof fetch === 'undefined') return;
    if (now && this.retryTimer) clearTimeout(this.retryTimer), (this.retryTimer = null);
    const ctl = (this.ctl = new AbortController());
    this.lastSeen = Date.now();
    if (!this.watchdog)
      this.watchdog = setInterval(() => {
        // No heartbeat for over a minute: the connection is half-open; start again.
        if (this.ctl && Date.now() - this.lastSeen > HEARTBEAT_GRACE) this.reconnect();
      }, 15_000);
    void this.read(ctl).finally(() => {
      if (this.ctl !== ctl) return;
      this.ctl = null;
      this.drop();
      this.schedule();
    });
  }

  private async read(ctl: AbortController) {
    let res: Response;
    try {
      res = await fetch(this.base, { credentials: 'same-origin', headers: { Accept: 'text/event-stream' }, signal: ctl.signal, cache: 'no-store' });
    } catch {
      return;
    }
    // Off on this server (LIVE_TYPING=off): stay quiet for the rest of the page.
    if (res.status === 404) {
      this.disabled = true;
      return;
    }
    if (!res.ok || !res.body || !(res.headers.get('Content-Type') ?? '').startsWith('text/event-stream')) return;
    const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
    let buf = '';
    try {
      for (;;) {
        const { value, done } = await reader.read();
        if (done) return;
        this.lastSeen = Date.now();
        buf += value;
        let cut: number;
        while ((cut = buf.indexOf('\n\n')) >= 0) {
          const frame = buf.slice(0, cut);
          buf = buf.slice(cut + 2);
          let type = 'message';
          let data = '';
          for (const line of frame.split('\n')) {
            if (line.startsWith('event: ')) type = line.slice(7);
            else if (line.startsWith('data: ')) data += line.slice(6);
          }
          if (data) this.handle(type, JSON.parse(data) as Wire);
        }
      }
    } catch {
      return;
    }
  }

  handle(type: string, e: Wire) {
    if (type === 'hello') {
      this.conn = e.conn ?? null;
      this.me = e.user?.id ?? this.me;
      this.retry = 0;
      for (const rec of this.records.keys()) void this.join(rec);
      return;
    }
    const r = e.record ? this.records.get(e.record) : undefined;
    if (!r || !e.record) return;
    if (type === 'gone') {
      for (const [k, p] of r.peers) if (p.conn === e.conn) r.peers.delete(k);
    } else if (type === 'state' && e.conn && e.user && e.field) {
      const key = e.conn + '|' + e.field;
      this.seen.add(e.record + '\n' + e.field);
      if (e.saved) void this.reload(e.record, e.field, e.user);
      if (!e.editing && !e.saved) r.peers.delete(key);
      else {
        const prev = r.peers.get(key);
        const text = e.text ?? null;
        r.peers.set(key, {
          conn: e.conn,
          user: e.user,
          editing: !!e.editing,
          text,
          saved: !!e.saved,
          typedAt: prev && prev.text === text ? prev.typedAt : text !== null ? Date.now() : 0,
          field: e.field,
        });
      }
    } else return;
    this.notify(e.record);
  }
}

let client: LiveClient | null = null;
function live(): LiveClient {
  return (client ??= new LiveClient());
}

/** A handle for one field of one record ("event:123", "description"). */
export function presence(record: string, field: string, opts: PresenceOptions = {}): Presence {
  return presenceOn(live(), record, field, opts);
}

function presenceOn(c: LiveClient, record: string, field: string, opts: PresenceOptions): Presence {
  const overwrites = opts.overwrites !== false;
  return {
    record,
    field,
    peers: () => c.peers(record, field),
    lastSaved: () => (overwrites ? c.lastSaved(record, field) : null),
    ownSave: () => (overwrites ? c.ownSave(record, field) : null),
    subscribe: (cb) => c.subscribe(record, cb, opts.within ?? ''),
    editing: (on, text) => c.setMine(record, field, { editing: on, ...(text !== undefined ? { text } : {}), saved: false }, 0),
    typing: (text) => c.setMine(record, field, { editing: true, text, saved: false }, TYPING_MS),
    refresh: () => void c.reload(record, field),
    saved: (text) => {
      if (overwrites) c.markSaved(record, field, text);
    },
  };
}

/** Presence for a field, or null while the record has no id yet (a new draft). */
export function usePresence(record: string | null | undefined, field: string, opts: PresenceOptions = {}): Presence | null {
  const overwrites = opts.overwrites !== false;
  return useMemo(() => (record ? presence(record, field, { overwrites, within: opts.within }) : null), [record, field, overwrites]);
}

/** The peers in a field, kept current; re-renders on every change and as "typing…" fades. */
export function usePeers(p: Presence | null | undefined): Peer[] {
  const [, bump] = useState(0);
  useEffect(() => {
    if (!p) return;
    const off = p.subscribe(() => bump((n) => n + 1));
    // "typing…" turns back into "editing" a few seconds after the last keystroke.
    const t = setInterval(() => p.peers().some((x) => x.text !== null) && bump((n) => n + 1), 1500);
    return () => {
      off();
      clearInterval(t);
    };
  }, [p]);
  return p ? p.peers() : [];
}

/** Whether a peer typed in the last few seconds. */
export const isTyping = (p: Peer, now = Date.now()) => p.editing && p.typedAt > 0 && now - p.typedAt < 3000;

/** Tests: a client against another endpoint, and its event handler. */
export const __test = { LiveClient, presenceOn };
