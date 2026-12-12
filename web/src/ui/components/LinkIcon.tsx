import type { ComponentChildren } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import type { ClubLinkName } from '../../core/constants';
import { isLinkIcon, uploadedIconUrl } from '../../lib/linkIcons';
import './link-icon.css';

/**
 * The icon of a club link: a built-in one in the text's colour, or the club's own picture. `children`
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

export function BuiltInIcon({ name }: { name: string }) {
  return <span class="link-icon link-icon--drawn" aria-hidden="true" style={{ '--icon': `url("/link-icons/${name}.svg")` }} data-link-icon={name} />;
}
