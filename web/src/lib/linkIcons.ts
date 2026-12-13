import { LINK_ICONS, type ClubLinkName, type LinkIconName } from '../core/constants';
import { endpointUrl } from './api/client';

/** What each built-in icon is called, and other words the picker's search finds it by. */
const NAMES: Record<LinkIconName, readonly [label: string, also?: string]> = {
  'google-drive': ['Google Drive', 'files'],
  'google-docs': ['Google Docs', 'document'],
  'google-sheets': ['Google Sheets', 'spreadsheet'],
  'google-slides': ['Google Slides', 'deck presentation'],
  'google-forms': ['Google Forms', 'survey'],
  notion: ['Notion', 'wiki'],
  onedrive: ['OneDrive', 'microsoft files'],
  dropbox: ['Dropbox', 'files'],
  figma: ['Figma', 'design'],
  canva: ['Canva', 'design'],
  github: ['GitHub', 'code'],
  discord: ['Discord', 'chat'],
  slack: ['Slack', 'chat'],
  instagram: ['Instagram', 'social photos'],
  linkedin: ['LinkedIn', 'social'],
  youtube: ['YouTube', 'video'],
  zoom: ['Zoom', 'call meeting'],
  link: ['Link', 'url generic'],
  website: ['Website', 'globe world'],
  folder: ['Folder', 'files'],
  document: ['Document', 'file page'],
  form: ['Form', 'survey checklist'],
  calendar: ['Calendar', 'dates schedule'],
  // Luma has no icon of its own here: the one the free sets call "Luma" belongs to another company.
  event: ['Event', 'ticket luma'],
  people: ['People', 'team members'],
  video: ['Video', 'recording'],
};

/** The plain icons, drawn in the text's colour. The others are their brands' own logos, in full colour. */
const PLAIN: readonly LinkIconName[] = ['link', 'website', 'folder', 'document', 'form', 'calendar', 'event', 'people', 'video'];
export const isBrandIcon = (name: LinkIconName) => !PLAIN.includes(name);
/** The black logos: each has a second file, `<name>-dark.svg`, for the dark theme. */
const WITH_DARK: readonly LinkIconName[] = ['notion', 'github'];
export const hasDarkIcon = (name: LinkIconName) => WITH_DARK.includes(name);
/** The logos of one deep blue: too dark for the dark theme (under 3:1), so they stand on a white plate there. */
const ON_PLATE: readonly LinkIconName[] = ['linkedin', 'dropbox', 'discord'];
export const needsPlate = (name: LinkIconName) => ON_PLATE.includes(name);

export const linkIconLabel = (name: LinkIconName) => NAMES[name][0];
export const isLinkIcon = (icon: string): icon is LinkIconName => (LINK_ICONS as readonly string[]).includes(icon);

/** The built-in icons whose name, or another word for them, contains `q`; names that start with it first. */
export function findLinkIcons(q: string): LinkIconName[] {
  const term = q.trim().toLowerCase();
  const starts = (n: LinkIconName) => Number(NAMES[n][0].toLowerCase().startsWith(term));
  return LINK_ICONS.filter((n) => NAMES[n].join(' ').toLowerCase().includes(term)).sort((a, b) => starts(b) - starts(a));
}

/** The address of a link's uploaded icon; a new picture has a new one. Null when it has none. */
export const uploadedIconUrl = (link: ClubLinkName, icon: string) => (icon.startsWith('upload:') ? `${endpointUrl('linkIconGet', { params: { link } })}?v=${icon.slice(7)}` : null);
