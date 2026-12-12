/** What the server takes as a picture (server/internal/pictures); it checks the file itself again. */
export const PICTURE_TYPES = ['image/png', 'image/jpeg', 'image/webp'];
const MAX_BYTES = 5 * 1024 * 1024;
const MAX_SVG_BYTES = 200 * 1024;

/** Why a picked file can't be used, or '' when it can. `types` are the kinds allowed here. */
export function pictureProblem(file: Pick<File, 'name' | 'type' | 'size'>, types: readonly string[] = PICTURE_TYPES): string {
  const svg = types.includes('image/svg+xml');
  if (!types.includes(file.type)) return `${file.name} can’t be used. Choose a PNG, JPG${svg ? ', WebP or SVG' : ' or WebP'} file.`;
  if (file.size > MAX_BYTES) return `${file.name} is over 5 MB. Choose a smaller one.`;
  if (file.type === 'image/svg+xml' && file.size > MAX_SVG_BYTES) return `${file.name} is over 200 KB. Choose a simpler SVG.`;
  return '';
}

/** Said when the browser can't show a picked file: it is damaged, or not the kind its name says. */
export const unreadable = (file: Pick<File, 'name'>) => `${file.name} can’t be opened as a picture. Choose another one.`;
