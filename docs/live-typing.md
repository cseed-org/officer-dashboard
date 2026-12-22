# Rich text and live typing

Long text fields (event descriptions, contact notes, briefs, justifications, comments) use a
Notion-style editor that saves Markdown. While officers edit one, others on the same record see
who is typing and the text as it changes. Justifications are only written on a new request, so
nobody sees them live.

## The editor

`<RichText value onChange>` in `web/src/ui/richtext/` replaces a `<textarea>`. It also takes
`name`/`defaultValue` for uncontrolled forms (a hidden input carries the Markdown), `required`,
`maxLength` (input past it is refused, as in a textarea), `placeholder`, `size` (`short`, `normal`) and an optional `presence`
(below). `<RichTextView value>` renders the same Markdown read-only with the same styles
(`richtext.css`, the type scale and tokens from `web/design/spec.md`).

- **Storage.** Markdown, in the same columns and API fields as before. Old plain text stays
  valid: a single line break is a line break and a bare URL or email is a link, so existing
  values display and save back unchanged. Only an address in angle brackets (`<https://…>`)
  now shows its brackets.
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
  handle beside the line under the pointer or the cursor: drag it to move the line, or open its
  menu to add a line below, move, duplicate, delete or change it. Read-only fields have none.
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
  checks the session, then the tab's joined records: the stream ends once the person is signed
  out, expired or deactivated, and a record they may no longer read is dropped from the tab, with
  its drafts. One pass over the records has five seconds. Records it does not reach go first next
  time, so if checks are slow, a record waits at most one heartbeat per record the tab has open.
  A check that fails changes nothing and is asked again.
- **Stream.** `GET /api/live` sends `hello` (the tab's `conn` id and user), then `state`
  events (`record`, `conn`, `user`, `field`, `editing`, `text`, `saved`, `at`) and `gone` when a
  peer's tab leaves the record, closes or may no longer read it. A tab that loses a record gets
  `gone` for each peer there. A `: ping` comment every 25 s keeps proxies from closing it;
  `retry: 3000`.
- **Ops.** `POST /api/live` with `{conn, op, record, field?, editing?, text?, saved?}`. `join`
  answers with the drafts already open on the record; `typing` needs a join first (409).
  The tab waits for the join response before sending field updates and finishes pending saves
  before leaving or rejoining that record. Each POST has a five-second deadline. Drafts are sent at most
  every ~300 ms. Unknown `conn` is 404 (the client reconnects), too large 413, too fast 429.
- **Saves.** Once a form's write succeeds, it calls `presence.saved(text)`, which sends the
  text as `saved`; a failed or cancelled save sends nothing. Peers are told who saved the
  field, never the text: each tab reads the record through its page's own endpoint (`stored` in
  `web/src/lib/live.ts`) and takes what it holds. It also reads once after each own save, which
  stands until that read finds other text. Only the newest read counts, so the record decides
  which save is newest. A read that fails, other than with a 4xx, is tried again after five
  seconds. Text found without a save notice is shown as "Someone"'s. A tab with no local edits
  takes the text in place ("Updated with Alex's saved changes.", which fades). A tab with edits
  shows a warning, and its save first asks "Alex changed this while you were editing", with
  **Keep yours** or **Take theirs**. A warning still open when the tab's own save succeeds
  stays until that read. An unanswered one also outlasts closing the editor, another save by a
  peer and a reconnect. Create-only fields (comments, check-ins, audit notes, outreach
  entries) use `usePresence(record, field, { overwrites: false })`: peers and "typing…" show,
  but saving one adds an entry, so it never sends `saved` or asks.
- **Reconnects.** The client reconnects with backoff (1 s doubling to 30 s, with jitter), when
  the tab becomes visible, and after 70 s with no data; it then rejoins and resends open drafts.
  A lost join response also triggers a reconnect. After rejoining, the tab reads the record again
  for each field it is typing in or heard another tab in. A save in any other field while the
  stream was down can be missed; reopening the record loads the persisted text.
  A 404 on the stream means live typing is off, and the client stays quiet.
- **Limits.** Nothing is persisted. 400 streams, 12 per person, 64 records per tab, 20,000
  characters per draft, 40 ops per 5 s per tab; a tab that falls 64 events behind is dropped.
  Unsaved text held in memory is capped at 1 MB per person and 32 MB in all; a draft past a cap
  is 413 and the earlier one stays. Only the fields in `liveFields`
  (`server/internal/api/live.go`) are accepted, else 400: add a new `usePresence` field there.
  Saved values keep the server's existing field limits.

`LIVE_TYPING=off` turns the channel off (both endpoints answer 404); the editor keeps working.

**Cloudflare: none.** Tunnel and Access pass Server-Sent Events through; the server disables
buffering (`X-Accel-Buffering: no`, `Cache-Control: no-transform`) and the heartbeat keeps idle
streams open.
