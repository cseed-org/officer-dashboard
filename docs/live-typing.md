# Rich text and live typing

Long text fields use an editor that saves Markdown. While officers edit one, others on the same record see who is typing
and the text as it changes.

## The editor

`<RichText>` in `web/src/ui/richtext/` replaces a `<textarea>`, controlled (`value`, `onChange`) or uncontrolled (`name`,
`defaultValue`). `<RichTextView value>` shows the same Markdown read-only.

- A controlled form that checks for unsaved changes must pass `onAdopt`. It is called when someone else's saved text is
  found, so the form can count that text as saved.
- The value is plain Markdown in the same column as before, so old plain text shows and saves back unchanged.
  Only an address in angle brackets now shows its brackets.
- **Safety:** rendering builds elements, never HTML. Raw HTML shows as text. Links keep only `http`, `https` and `mailto`.
- `shorten` on the view shows part of a text, as the notes do until **Show all notes**.
- The editor loads on first use, and the text shows plain until then. Previews in cards and tables use `plainText()` from
  `plain.ts`, which never loads it.
- Short inputs stay plain: bios, link lists, invite emails and finance line notes. So do descriptions of invitations that
  arrive from Google.

## Live typing

`server/internal/live` is the channel and `web/src/lib/live.ts` its client. A form passes
`presence={usePresence('<kind>:<id>', '<field>')}`. A new record has no ID yet, so it has no presence. The editor works
without the channel, and `LIVE_TYPING=off` turns it off (both endpoints answer 404).

**Who.** Officers' browser sessions only; agents and tokens are refused. Joining a record asks `liveAllow`
(`server/internal/api/live.go`), which applies the read rule of that record: a draft purchase request is open to its
requester and `approve_purchases` only. Every 25 seconds the server checks again. The stream ends when the person is
signed out or deactivated, and a record they may no longer read is dropped.

**To add a field**, call `usePresence` and add the field to `liveFields` in `server/internal/api/live.go`; others are
refused (400). Keep a retired field there for tabs on an older bundle.

**Protocol.** `GET /api/live` is one event stream per tab. It sends `hello` with the tab's `conn`, then `state` for each
change by a peer and `gone` when one leaves. `POST /api/live` takes `{conn, op, record, field?, editing?, text?, saved?}`
with `op` `join`, `typing` or `leave`. Typing before joining is 409, an unknown `conn` 404, text over a limit 413 and
posting too fast 429.

**Saves.**

- After a successful write, the form calls `presence.saved(text)`. A failed or cancelled save sends nothing.
- Peers are told who saved, never the text. Each tab reads the record through its own endpoint, so the record decides
  which save is newest.
- A tab without edits takes the saved text. A tab with edits shows a warning, and saving there asks first: **Keep yours**
  or **Take theirs**.
- **Notes** take entries on top at any time ([API](api.md#notes)). The server announces one as a save. An editor with
  `mergeTop` puts what was added above the text it started from above the unsaved text too, without a question, and the
  cursor stays. `sent` holds what the form sent without hearing an answer: found stored, it counts as the text started
  from. `presence.refresh()` reads the record after a failed save, so that the editor asks when it holds other text.
- Fields that only add an entry, such as comments and check-ins, use `usePresence(record, field, { overwrites: false })`.
  They never send `saved` and never ask.

**Reconnecting.** The client reconnects with backoff (1 to 30 seconds), rejoins, sends its open drafts again, and reads
the record for each field it is typing in or heard a peer in. A save in another field while the stream was down can be
missed until the record is reopened.

**Limits.** Nothing is stored. 400 streams, 12 per person, 64 records per tab, 60,000 characters per draft, 40 posts per
5 seconds per tab, and 1 MB of drafts per person and 32 MB in all. A tab 64 events behind is dropped. The limits are in
`server/internal/live/live.go`.

Cloudflare needs no setting: the server turns buffering off and pings every 25 seconds.
