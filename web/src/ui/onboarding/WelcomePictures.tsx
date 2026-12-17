import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { api } from '../../lib/api/client';
import type { WelcomePicture } from '../../lib/contracts';

/** How many languages go by before the next picture. */
export const LANGUAGES_PER_PICTURE = 3;
const FADE_MS = 900;

/** A picture that is decoded and can be shown without a blank frame. */
async function ready(p: WelcomePicture) {
  const img = new Image();
  img.src = p.url;
  await img.decode();
}

/**
 * The club's own pictures behind the words of the hello screen (Settings > Welcome pictures), over
 * its usual background: each fades in over the one before. A picture that hasn't arrived or can't be
 * read leaves what is there, so with none the screen is as it always was. `languages` counts the
 * language changes so far. They only fade, so reduced motion keeps them.
 */
export function WelcomePictures({ languages, onShown }: { languages: number; onShown: (url: string) => void }) {
  const [pictures, setPictures] = useState<WelcomePicture[]>([]);
  /** The picture on top, and the one under it that it fades in over. */
  const [shown, setShown] = useState<WelcomePicture[]>([]);
  /** The top one has faded in: it is all there is to draw, so the press that follows has one layer to fade. */
  const [settled, setSettled] = useState(false);
  useEffect(() => {
    if ((navigator as Navigator & { connection?: { saveData?: boolean } }).connection?.saveData) return;
    let live = true;
    api('welcomePicturesList').then((r) => live && setPictures(r.pictures), () => {});
    return () => { live = false; };
  }, []);
  const on = useRef('');
  const turn = Math.floor(languages / LANGUAGES_PER_PICTURE);
  useEffect(() => {
    const next = pictures[turn % pictures.length];
    if (!next) return;
    let live = true;
    ready(next).then(() => {
      if (!live) return;
      if (next.id !== on.current) {
        on.current = next.id;
        setSettled(false);
        setShown((s) => [...s.slice(-1), next]);
      }
      const after = pictures[(turn + 1) % pictures.length]!;
      if (after !== next) ready(after).catch(() => {});
    }, () => {});
    return () => { live = false; };
  }, [pictures, turn]);
  const top = shown[shown.length - 1];
  const layer = useRef<HTMLDivElement>(null);
  // By script, as the words are: the site turns CSS animations off for reduced motion, which would make this a hard cut.
  useLayoutEffect(() => {
    if (!top || settled) return;
    // The first one fades in with its shade; a later one over the picture before it.
    const el = shown.length === 1 ? layer.current : layer.current?.querySelector('.wi-picture:last-of-type');
    const fade = el?.animate([{ opacity: 0 }, { opacity: 1 }], { duration: FADE_MS, easing: 'ease-in-out' });
    fade?.finished.then(() => {
      setShown([top]);
      setSettled(true);
      onShown(top.url);
    }, () => {});
    return () => fade?.cancel();
  }, [top?.id]);
  if (!top) return null;
  return (
    <div class="wi-pictures" ref={layer} data-settled={settled ? '' : undefined} data-wi-pictures>
      {shown.map((p) => (
        <img key={p.id} class="wi-picture" src={p.url} alt={p === top ? p.alt : ''} width={p.width} height={p.height} data-wi-picture={p.id} />
      ))}
    </div>
  );
}
