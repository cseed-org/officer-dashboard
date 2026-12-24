import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { MAX_WELCOME_PICTURES } from '../../../core/constants';
import { api } from '../../../lib/api/client';
import type { WelcomePicture } from '../../../lib/contracts';
import { PICTURE_TYPES, WELCOME_PICTURE_MB, welcomePictureProblem, unreadable } from '../../../lib/pictures';
import { Icon } from '../../components/Icon';
import { errorMessage, ErrorState, Loading } from '../../components/states';
import { useSettingsForm } from '../form';
import { FileImage } from './LinkIconPicker';
import './welcome-pictures.css';

/** A picture in the list: one the server has (`url`), or a file added here and not saved yet. */
interface Item { key: string; alt: string; url?: string; file?: File }
const items = (pictures: readonly WelcomePicture[]): Item[] => pictures.map(({ id, alt, url }) => ({ key: id, alt, url }));
const same = (a: readonly Item[], b: readonly Item[]) => a.length === b.length && a.every((x, i) => x.key === b[i]!.key && x.alt.trim() === b[i]!.alt);
let added = 0;

/** Settings > Welcome pictures: what is behind the words on the hello screen (onboarding/WelcomePictures.tsx). */
export function WelcomePicturesPanel() {
  const [saved, setSaved] = useState<Item[] | null>(null);
  const [draft, setDraft] = useState<Item[]>([]);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [errors, setErrors] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState('');
  const failed = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLOListElement>(null);
  const file = useRef<HTMLInputElement>(null);
  /** The button to focus once the list has been drawn again: moving a row in the page takes its focus away. */
  const focus = useRef<string | null>(null);
  const load = () => {
    setLoadError(null);
    api('welcomePicturesList').then(({ pictures }) => { setSaved(items(pictures)); setDraft(items(pictures)); }, setLoadError);
  };
  useEffect(load, []);
  useEffect(() => { if (errors.length) failed.current?.scrollIntoView({ block: 'nearest' }); }, [errors]);
  useLayoutEffect(() => {
    if (focus.current === null) return;
    (list.current?.querySelector<HTMLElement>(focus.current) ?? file.current)?.focus();
    focus.current = null;
  }, [draft]);
  const dirty = !!saved && !same(draft, saved);
  const { props } = useSettingsForm(dirty, busy);

  const add = (e: { currentTarget: HTMLInputElement }) => {
    const files = Array.from(e.currentTarget.files ?? []);
    e.currentTarget.value = '';
    const good = files.filter((f) => !welcomePictureProblem(f));
    const room = MAX_WELCOME_PICTURES - draft.length;
    const fresh = good.slice(0, room).map((f) => ({ key: `new-${++added}`, alt: '', file: f }));
    setErrors([...files.map((f) => welcomePictureProblem(f)).filter(Boolean), ...(good.length > room ? [`The hello screen has room for ${MAX_WELCOME_PICTURES} pictures, so not all were added.`] : [])]);
    if (!fresh.length) return;
    focus.current = `[data-picture="${fresh[0]!.key}"] .input`;
    setDraft([...draft, ...fresh]);
  };
  /** A file the browser can't show goes again; the others stay. */
  const refuse = ({ key, file }: Item) => {
    // On to the next one to describe, or the Add button.
    if (list.current?.querySelector(`[data-picture="${key}"]`)?.contains(document.activeElement)) focus.current = '[data-picture^="new-"] .input:placeholder-shown';
    setErrors((e) => [...e, unreadable(file!)]);
    setDraft((d) => d.filter((x) => x.key !== key));
  };
  const move = (i: number, by: 1 | -1) => {
    const next = [...draft];
    const [item] = next.splice(i, 1);
    next.splice(i + by, 0, item!);
    const to = i + by;
    const way = to === 0 ? 1 : to === next.length - 1 ? -1 : by;
    focus.current = `[data-picture="${item!.key}"] [data-move="${way}"]`;
    setSaid(`Picture ${to + 1} of ${next.length}`);
    setDraft(next);
  };
  const remove = (i: number) => {
    const next = draft.filter((_, at) => at !== i);
    const after = next[Math.min(i, next.length - 1)];
    // With none left, the Add button.
    focus.current = after ? `[data-picture="${after.key}"] [data-remove]` : '[data-picture]';
    setSaid('Picture removed. Save to keep the change.');
    setDraft(next);
  };

  async function save(e: Event) {
    e.preventDefault();
    if (!saved) return;
    setBusy(true); setErrors([]);
    let have = saved;
    let want = draft;
    const arrange = async () => {
      const keep = want.filter((x) => !x.file);
      const removed = have.filter((x) => !keep.some((k) => k.key === x.key)).map((x) => x.key);
      if (same(keep, have)) return;
      const base = have.map(({ key, alt }) => ({ id: key, alt }));
      const pictures = keep.map(({ key, alt }) => ({ id: key, alt: alt.trim() }));
      have = items((await api('welcomePicturesPut', { body: { base, pictures, removed } })).pictures);
      want = want.map((x) => x.file ? x : have.find((p) => p.key === x.key)!);
      setDraft(want);
      setSaved(have);
    };
    let at = '';
    try {
      // Removals first, so a full list has room; then each new picture; then the order of them all.
      await arrange();
      for (const item of want) {
        if (!item.file) continue;
        at = `${item.file.name} wasn’t saved. `;
        const body = new FormData();
        body.set('file', item.file);
        body.set('alt', item.alt.trim());
        // The answer lists every picture. One that someone else added stays out of `have`, or arrange() would remove it.
        have = [...have, items((await api('welcomePictureAdd', { body })).pictures).pop()!];
        // It is the server's now, so another try after a later failure doesn't add it twice.
        want = want.map((x) => (x.key === item.key ? have[have.length - 1]! : x));
        setSaved(have);
        setDraft(want);
      }
      at = '';
      await arrange();
      setDraft(have);
    } catch (e) { setErrors([at + errorMessage(e)]); } finally { setBusy(false); }
  }

  if (loadError) return <ErrorState error={loadError} onRetry={load} />;
  if (!saved) return <Loading rows={3} label="Loading welcome pictures" />;
  const full = draft.length >= MAX_WELCOME_PICTURES;
  return (
    <form class="form" {...props} onSubmit={save} data-welcome-pictures>
      {draft.length ? (
        <ol class="swp" ref={list}>
          {draft.map((item, i) => {
            const id = `welcome-alt-${item.key}`;
            const place = `picture ${i + 1}`;
            return (
              <li key={item.key} data-picture={item.key}>
                {item.file ? <FileImage file={item.file} class="swp-img" onUnread={() => refuse(item)} /> : <img class="swp-img" src={item.url} alt="" loading="lazy" />}
                <div class="field">
                  <label class="field-label" for={id}>What it shows<span class="visually-hidden">, {place}</span></label>
                  <input id={id} class="input" value={item.alt} maxLength={200} required disabled={busy} placeholder="Officers at demo night"
                    onInput={(e) => { const alt = e.currentTarget.value; setDraft((d) => d.map((x) => (x.key === item.key ? { ...x, alt } : x))); }} />
                </div>
                <div class="swp-tools">
                  <button type="button" class="icon-btn" aria-label={`Move ${place} up`} title="Move up" disabled={busy || i === 0} onClick={() => move(i, -1)} data-move="-1"><Icon name="arrow-up" size={16} /></button>
                  <button type="button" class="icon-btn" aria-label={`Move ${place} down`} title="Move down" disabled={busy || i === draft.length - 1} onClick={() => move(i, 1)} data-move="1"><Icon name="arrow-down" size={16} /></button>
                  <button type="button" class="icon-btn" aria-label={`Remove ${place}`} title="Remove" disabled={busy} onClick={() => remove(i)} data-remove><Icon name="trash" size={16} /></button>
                </div>
              </li>
            );
          })}
        </ol>
      ) : (
        <p class="st-empty">No pictures. The hello screen shows its usual background.</p>
      )}
      <div class="swp-add">
        <label class={`btn swp-file${full || busy ? ' is-disabled' : ''}`}>
          <Icon name="plus" size={14} />
          Add pictures
          <input ref={file} type="file" form="" multiple accept={PICTURE_TYPES.join(',')} disabled={full || busy} onChange={add} aria-describedby="welcome-pictures-hint" />
        </label>
        <p class="field-hint" id="welcome-pictures-hint">
          {full ? `That is all ${MAX_WELCOME_PICTURES}. Remove one to add another.` : `PNG, JPG or WebP, up to ${WELCOME_PICTURE_MB} MB each. Wide ones fit best; a phone shows the middle.`}
        </p>
      </div>
      {errors.length > 0 && <div class="notice notice--negative" role="alert" ref={failed}>{errors.map((m) => <p key={m}>{m}</p>)}</div>}
      <p class="snote">After saving, play the hello screen under <a href="/settings#tour">Tour and intro</a>.</p>
      <p class="visually-hidden" role="status">{said}</p>
    </form>
  );
}
