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

/**
 * The main colour each brand publishes, for its icon: one value, or `{ light, dark }` where it needs
 * another on one theme. It must have 3:1 against the card and against a row under the pointer in both
 * (link-icons.spec.ts): the published colour is mixed with black for light, or white for dark, in steps
 * of 5% until it has. Null is the text's colour. The plain icons are not here, so they keep the text's.
 *
 * Read from Simple Icons 16.40.0; Canva, Slack and LinkedIn from 13.0.0 and OneDrive from 12.0.0, the
 * versions that have them. The page each colour comes from is beside it.
 */
const COLORS: Partial<Record<LinkIconName, string | { light: string | null; dark: string | null }>> = {
  'google-drive': '#4285f4', // developers.google.com/drive/web/branding
  'google-docs': '#4285f4', // google.com/docs/about
  'google-sheets': { light: '#2f974b', dark: '#34a853' }, // #34a853, sheets.google.com
  'google-slides': { light: '#a37a03', dark: '#fbbc04' }, // #fbbc04, slides.google.com
  'google-forms': { light: '#7248b9', dark: '#8e6dc7' }, // #7248b9, about.google/products
  notion: { light: '#000000', dark: null }, // #000000, notion.so
  onedrive: { light: '#0078d4', dark: '#0d7fd6' }, // #0078d4, developer.microsoft.com/fluentui (product colours)
  dropbox: { light: '#0061ff', dark: '#1a71ff' }, // #0061ff, dropbox.com/branding
  figma: '#f24e1e', // figma.com/using-the-figma-brand
  canva: { light: '#009399', dark: '#00c4cc' }, // #00c4cc, canva.com
  github: { light: '#181717', dark: null }, // #181717, github.com/logos
  discord: { light: '#5865f2', dark: '#606df3' }, // #5865f2, discord.com/branding
  slack: { light: '#4a154b', dark: '#927393' }, // #4a154b, slack.com/brand-guidelines
  instagram: '#ff0069', // about.meta.com/brand/resources/instagram
  linkedin: { light: '#0a66c2', dark: '#2f7dcb' }, // #0a66c2, brand.linkedin.com
  youtube: '#ff0000', // youtube.com/howyoutubeworks/resources/brand-resources
  zoom: { light: '#0b5cff', dark: '#3074ff' }, // #0b5cff, brand.zoom.us/media-library
};

/** A built-in icon's colour on each theme; null is the text's colour. */
export function linkIconColors(name: LinkIconName): { light: string | null; dark: string | null } {
  const c = COLORS[name] ?? null;
  return typeof c === 'string' || !c ? { light: c, dark: c } : c;
}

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
