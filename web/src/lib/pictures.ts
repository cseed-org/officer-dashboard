/** What the server takes as a picture (server/internal/pictures); it checks the file itself again. */
export const PICTURE_TYPES = ['image/png', 'image/jpeg', 'image/webp'];
export const WELCOME_PICTURE_MB = 10;
const MAX_SVG_BYTES = 200 * 1024;

/** Why a picked file can't be used, or '' when it can. `types` are the kinds allowed here. */
export function pictureProblem(file: Pick<File, 'name' | 'type' | 'size'>, types: readonly string[] = PICTURE_TYPES, maxMB = 5): string {
  const svg = types.includes('image/svg+xml');
  if (!types.includes(file.type)) return `${file.name} can’t be used. Choose a PNG, JPG${svg ? ', WebP or SVG' : ' or WebP'} file.`;
  if (file.size > maxMB * 1024 * 1024) return `${file.name} is over ${maxMB} MB. Choose a smaller one.`;
  if (file.type === 'image/svg+xml' && file.size > MAX_SVG_BYTES) return `${file.name} is over 200 KB. Choose a simpler SVG.`;
  return '';
}

export const welcomePictureProblem = (file: Pick<File, 'name' | 'type' | 'size'>) =>
  pictureProblem(file, PICTURE_TYPES, WELCOME_PICTURE_MB);

/** Said when the browser can't show a picked file: it is damaged, or not the kind its name says. */
export const unreadable = (file: Pick<File, 'name'>) => `${file.name} can’t be opened as a picture. Choose another one.`;
