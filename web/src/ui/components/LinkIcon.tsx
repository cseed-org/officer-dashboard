import type { ComponentChildren } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import type { ClubLinkName, LinkIconName } from '../../core/constants';
import { hasDarkIcon, isBrandIcon, isLinkIcon, needsPlate, uploadedIconUrl } from '../../lib/linkIcons';
import './link-icon.css';

/**
 * The icon of a club link: a built-in one, or the club's own picture. `children`
 * show for a link without one, and when its picture can't be loaded. Decoration: the link says its name.
 */
export function LinkIcon({ link, icon = '', children }: { link: ClubLinkName; icon?: string; children: ComponentChildren }) {
  const src = uploadedIconUrl(link, icon);
  const [failed, setFailed] = useState(false);
  useEffect(() => setFailed(false), [src]);
  if (src && !failed) return <img class="link-icon" src={src} alt="" width={18} height={18} onError={() => setFailed(true)} data-link-icon="upload" />;
  if (isLinkIcon(icon)) return <BuiltInIcon name={icon} />;
  return <>{children}</>;
}

/** A brand's logo as its owner draws it, or a plain icon in the text's colour. */
export function BuiltInIcon({ name }: { name: LinkIconName }) {
  const file = `/link-icons/${name}.svg`;
  if (!isBrandIcon(name)) return <span class="link-icon link-icon--drawn" aria-hidden="true" style={{ '--icon': `url("${file}")` }} data-link-icon={name} />;
  if (!hasDarkIcon(name)) return <img class={`link-icon${needsPlate(name) ? ' link-icon--plate' : ''}`} src={file} alt="" width={18} height={18} data-link-icon={name} />;
  // Both are in the page and link-icon.css shows the theme's own; a lazy image that isn't shown is never fetched.
  return (
    <span class="link-icon link-icon--themed" data-link-icon={name}>
      <img src={file} alt="" width={18} height={18} loading="lazy" data-icon-for="light" />
      <img src={`/link-icons/${name}-dark.svg`} alt="" width={18} height={18} loading="lazy" data-icon-for="dark" />
    </span>
  );
}
