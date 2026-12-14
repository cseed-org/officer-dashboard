import { cpSync, readdirSync, readFileSync, statSync } from 'node:fs';

/** Vite plugin: copies the licence text of every npm package in the bundle to <out>/<name>@<version>. */
export default (out) => ({
  name: 'third-party-licenses',
  generateBundle(_options, bundle) {
    for (const id of Object.values(bundle).flatMap((file) => Object.keys(file.modules ?? {}))) {
      // Code that Vite and Rolldown add themselves has ids like `\0vite/preload-helper.js`.
      const [, root, name] = /^(.*node_modules\/|\0)((?:@[^/:]+\/)?[^/:]+)\//.exec(id.replaceAll('\\', '/')) ?? [];
      if (!name) continue;
      const dir = (root === '\0' ? 'node_modules/' : root) + name;
      const { version } = JSON.parse(readFileSync(`${dir}/package.json`, 'utf8'));
      const texts = readdirSync(dir)
        .filter((file) => /^(licen[cs]e|copying)(-\w+)?(\.(md|txt))?$/i.test(file))
        .filter((file) => statSync(`${dir}/${file}`).isFile() && statSync(`${dir}/${file}`).size > 0);
      if (!texts.length) throw new Error(`${name}@${version} has no licence text`);
      for (const file of texts) cpSync(`${dir}/${file}`, `${out}/${name}@${version}/${file}`);
    }
  },
});
