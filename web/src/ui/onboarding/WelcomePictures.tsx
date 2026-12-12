import { useEffect, useState } from 'preact/hooks';
import { api } from '../../lib/api/client';
import type { WelcomePicture } from '../../lib/contracts';

/** How many languages go by before the next picture. */
export const LANGUAGES_PER_PICTURE = 3;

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
export function WelcomePictures({ languages, onShown }: { languages: number; onShown: () => void }) {
  const [pictures, setPictures] = useState<WelcomePicture[]>([]);
  /** The picture on top, and the one under it that it fades in over. */
  const [shown, setShown] = useState<WelcomePicture[]>([]);
  useEffect(() => {
    if ((navigator as Navigator & { connection?: { saveData?: boolean } }).connection?.saveData) return;
    let live = true;
    api('welcomePicturesList').then((r) => live && setPictures(r.pictures), () => {});
    return () => { live = false; };
  }, []);
  const turn = Math.floor(languages / LANGUAGES_PER_PICTURE);
  useEffect(() => {
    const next = pictures[turn % pictures.length];
    if (!next) return;
    let live = true;
    ready(next).then(() => {
      if (!live) return;
      setShown((s) => (s[s.length - 1]?.id === next.id ? s : [...s.slice(-1), next]));
      const after = pictures[(turn + 1) % pictures.length]!;
      if (after !== next) ready(after).catch(() => {});
    }, () => {});
    return () => { live = false; };
  }, [pictures, turn]);
  if (!shown.length) return null;
  const top = shown[shown.length - 1]!;
  return (
    <div class="wi-pictures" data-wi-pictures>
      {shown.map((p) => (
        <img key={p.id} class="wi-picture" src={p.url} alt={p === top ? p.alt : ''} width={p.width} height={p.height} onAnimationEnd={onShown} data-wi-picture={p.id} />
      ))}
    </div>
  );
}
