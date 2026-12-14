# Rich text and live typing

Long text fields (event descriptions, contact notes, briefs, justifications, comments) use a
Notion-style editor that saves Markdown. While officers edit one, others on the same record see
who is typing and the text as it changes.

## The editor

`<RichText value onChange>` in `web/src/ui/richtext/` replaces a `<textarea>`. It also takes
`name`/`defaultValue` for uncontrolled forms (a hidden input carries the Markdown), `required`,
`maxLength` (input past it is refused, as in a textarea), `placeholder`, `size` (`short`, `normal`, `page`) and an optional `presence`
(below). `<RichTextView value>` renders the same Markdown read-only with the same styles
(`richtext.css`, the type scale and tokens from `web/design/spec.md`).

- **Storage.** Markdown, in the same columns and API fields as before. Old plain text stays
  valid: a single line break is a line break and a bare URL or email is a link, so existing
  values display and save back unchanged.
- **Blocks.** Headings 1–3, bulleted, numbered and checklist lists, quote, divider and code
  block; bold, italic, inline code and links.
- **Shortcuts.** `# `, `## `, `### `, `- `, `1. `, `[] `, `> `, `---`, three backticks, `**bold**`,
  `*italic*`, `` `code` ``; Mod-B/I/E/K; Tab and Shift-Tab nest list items; Mod-Enter ticks a
  checklist item; Backspace at the start of a block turns it back into text.
- **Slash menu.** Typing `/` at the start of a line or after a space opens a menu filtered by
  what follows; arrows move, Enter or Tab picks, Escape closes.
- **Paste.** Pasted Markdown is formatted; a URL pasted over selected text links it. Copying
  out gives Markdown.
- **Look.** No box border, the placeholder "Write something, or type / for commands", and one
  block handle (drag to move, click to add a block) shown on hover only.
- **Safety.** Rendering builds elements, never HTML: raw HTML in the text shows as text. Links
  keep only `http`, `https` and `mailto` and open with `rel="noopener noreferrer"`.
- **Loading.** ProseMirror and markdown-it load lazily (about 120 KB gzipped together), only
  when a page shows a field or a view; until then the text shows as plain text. Clamped
  previews (cards, table cells, "Latest:") use `plainText()` from `plain.ts`, which never loads
  them.

Short single-purpose inputs stay plain: bios, link lists, invite emails, finance line notes.
So do descriptions that arrive from Google (inbound calendar invitations), and the handoff kit
copies the description as its Markdown source.

## Live typing

`internal/live` is the channel; `web/src/lib/live.ts` is its client. The editor works without
it: a form passes `presence={usePresence('<kind>:<id>', '<field>')}` and the editor or view shows
peers through it. A new record has no id yet, so it has no presence.

```
browser tab ── GET  /api/live  (one event stream per tab) ──▶ internal/live hub (memory only)
            ── POST /api/live  {conn, op: join|typing|leave} ─▶   │ asks Allow(user, record)
                                                                  ▼
                                               internal/api liveAllow: the record's read rule
```

- **Who.** Officers' browser sessions only; agents and API tokens are refused. A join asks one
  permission function (`liveAllow`), which applies the read rule of the record's detail endpoint
  (a draft purchase request: its requester and `approve_purchases` only). Records are
  `event`, `contact`, `member`, `program`, `meeting`, `design`, `request` and `project`, and
  each must exist. Events only go to tabs that joined the same record. Every heartbeat (25 s)
  checks the session and each joined record again: the stream ends once the person is signed
  out, expired or deactivated, and a record they may no longer read is dropped from the tab.
  Peers then stop seeing that tab's drafts. The records of a tab share one five-second limit, so
  slow ones never delay the next session check. A failed or slow check changes nothing until the
  next one.
- **Stream.** `GET /api/live` sends `hello` (the tab's `conn` id and user), then `state`
  events (`record`, `conn`, `user`, `field`, `editing`, `text`, `saved`, `at`), `saved` after the
  tab's own save (below) and `gone` when a peer's tab closes. A `: ping` comment every 25 s keeps
  proxies from closing it; `retry: 3000`.
- **Ops.** `POST /api/live` with `{conn, op, record, field?, editing?, text?, saved?}`. `join`
  answers with the drafts already open on the record; `typing` needs a join first (409).
  The tab waits for the join response before sending field updates and finishes pending saves
  before leaving or rejoining that record. Each POST has a five-second deadline. Drafts are sent at most
  every ~300 ms. Unknown `conn` is 404 (the client reconnects), too large 413, too fast 429.
- **Saves.** Once a form's write succeeds, it calls `presence.saved(text)`, which sends the
  text as `saved`; a failed or cancelled save sends nothing. The hub then reads the field
  (`liveStored`) and tells peers it was saved only when the record holds that text, ignoring
  surrounding space; they get the stored text. If someone has already saved over it, or the
  record cannot be read, peers get an ordinary update instead; a newer save from a form brings
  its own notice. A tab with no local edits takes it
  in place ("Updated with Alex's saved changes.", which fades). A tab with edits shows a
  warning, and its save first asks "Alex changed this while you were editing", with **Keep
  yours** or **Take theirs**. Create-only fields (comments, check-ins, audit notes, outreach
  entries) use `usePresence(record, field, { overwrites: false })`: peers and "typing…" show,
  but saving one adds an entry, so it never sends `saved` or asks.
- **Which save is newest.** The hub looks up the saves of a field one at a time and tells each
  tab in that order, so order on a stream is the order the record held them. The saving tab gets
  a `saved` event (`record`, `field`, `text`: what the record holds) in its place among the
  others. It then keeps a save it heard of earlier, from a colleague or the same person's other
  tab, only if that is what the record holds; until the event comes, its own text stands. It
  also stands when the event has no `text` (the lookup failed) or the post fails. Saves made
  outside a form (API tokens, agents) send no notice.
- **Reconnects.** The client reconnects with backoff (1 s doubling to 30 s, with jitter), when
  the tab becomes visible, and after 70 s with no data; it then rejoins and resends open drafts.
  A lost join response also triggers a reconnect. Save notifications still queued when the
  stream drops can be missed by peers. Reopening the record loads the persisted text.
  A 404 on the stream means live typing is off, and the client stays quiet.
- **Limits.** Nothing is persisted. 400 streams, 12 per person, 64 records per tab, 20,000
  characters per draft, 40 ops per 5 s per tab; a tab that falls 64 events behind is dropped.
  Draft text held in memory is capped at 1 MB per tab, 4 MB per person and 32 MB in all; a
  draft past a cap is 413 and the earlier one stays. Only the fields in `liveFields`
  (`server/internal/api/live.go`) are accepted, else 400: add a new `usePresence` field there,
  and keep a retired one for tabs on an older bundle.
  Saved values keep the server's existing field limits.

`LIVE_TYPING=off` turns the channel off (both endpoints answer 404); the editor keeps working.

**Cloudflare: none.** Tunnel and Access pass Server-Sent Events through; the server disables
buffering (`X-Accel-Buffering: no`, `Cache-Control: no-transform`) and the heartbeat keeps idle
streams open.
