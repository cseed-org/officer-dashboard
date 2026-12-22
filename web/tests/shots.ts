export function shotsDir(name: string): string {
  return ['1', name].includes(process.env.SHOTS ?? '') ? `tmp/shots/${name}` : '';
}
