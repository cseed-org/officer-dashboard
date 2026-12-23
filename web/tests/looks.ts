import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname } from 'node:path';
import { gunzipSync, gzipSync } from 'node:zlib';
import type { BrowserContext, Page, Request, Route } from '@playwright/test';
import { recordAt } from '../src/lib/records';
import { THEMES, type Theme } from './helpers';

/** Saving and comparing how pages look, for looks.spec.ts. */

const save = (path: string, data: unknown) => {
  mkdirSync(dirname(path), { recursive: true });
  writeFileSync(path, gzipSync(JSON.stringify(data)));
};
const load = <T>(path: string): T => JSON.parse(gunzipSync(readFileSync(path)).toString()) as T;

type Answer = { status: number; type: string; body: string };
/** No answer comes sooner, so a page always gets to draw its loading state first. */
const LEAST_MS = 50;

/**
 * The server's answers. The first run saves them and a run that compares gets the same ones back, so
 * only the front end can differ between the two, and the second needs no database or sign-in.
 */
export class Answers {
  /** The state being opened: a question can have another answer later on. */
  state = '';
  readonly missing = new Set<string>();
  private readonly inFlight = new Set<Request>();
  private quietSince = Date.now();
  private readonly saved: Record<string, Answer[]>;

  constructor(private readonly page: Page, private readonly from: string | null) {
    this.saved = from ? load(from) : {};
    page.on('request', (r) => this.inFlight.add(r));
    const done = (r: Request) => { this.inFlight.delete(r); this.quietSince = Date.now(); };
    page.on('requestfinished', done);
    page.on('requestfailed', done);
    // A refusal whose body the page never reads doesn't finish.
    page.on('response', (r) => { if (r.status() >= 400) done(r.request()); });
  }

  async start(context: BrowserContext, origin: string) {
    await context.route((url) => url.origin !== origin && url.protocol.startsWith('http'), (route) => route.abort());
    if (this.from) await context.route((url) => !!recordAt(url.pathname), (route) => this.recordPage(route));
    await context.route((url) => /^\/(api|auth)\//.test(url.pathname), (route) => this.answer(route));
    // The live typing stream never ends. 404 is a server without it.
    await context.route('**/api/live', (route) => route.fulfill({ status: 404, json: {} }));
  }

  write(path: string) {
    save(path, this.saved);
  }

  /** Nothing asked for in the last moments: data, lazy modules, fonts and pictures are in. */
  async quiet() {
    const end = Date.now() + 20_000;
    this.quietSince = Date.now();
    while (this.inFlight.size > 0 || Date.now() - this.quietSince < 250) {
      if (Date.now() > end) throw new Error(`${this.state}: still loading after 20 s: ${[...this.inFlight].map((r) => r.url()).join(', ')}`);
      await this.page.waitForTimeout(50);
    }
  }

  private async answer(route: Route) {
    const url = new URL(route.request().url());
    const question = `${route.request().method()} ${url.pathname}${url.search}`;
    const key = `${this.state} ${question}`;
    const drawn = new Promise((done) => setTimeout(done, LEAST_MS));
    if (this.from) {
      const known = this.saved[key] ?? Object.entries(this.saved).find(([k]) => k.endsWith(` ${question}`))?.[1];
      if (!known) this.missing.add(question);
      const a = known && (known.length > 1 ? known.shift() : known[0]);
      await drawn;
      return route.fulfill(a ? { status: a.status, contentType: a.type, body: Buffer.from(a.body, 'base64') } : { status: 404, json: {} });
    }
    const a: Answer = { status: 0, type: '', body: '' };
    (this.saved[key] ??= []).push(a); // in the order asked, not answered
    try {
      const response = await route.fetch({ maxRedirects: 0 });
      const body = await response.body();
      Object.assign(a, { status: response.status(), type: response.headers()['content-type'] ?? '', body: body.toString('base64') });
      await drawn;
      await route.fulfill({ response, body });
    } catch {
      this.saved[key] = this.saved[key]!.filter((x) => x !== a); // the page went away
    }
  }

  /** A record's own address is its list page, as the Go server has it. A plain file server doesn't know that. */
  private async recordPage(route: Route) {
    const url = new URL(route.request().url());
    if (route.request().resourceType() !== 'document') return route.fallback();
    await route.fulfill({ response: await route.fetch({ url: `${url.origin}${recordAt(url.pathname)!.route.list}/` }) });
  }
}

/** Path in the page → what to call it, and its place in `styles` with its ::before and ::after (-1 when not drawn). */
type Element = [name: string, own: number, before: number, after: number];
interface Looks { props: string[]; styles: string[][]; elements: Record<string, Element> }

/** The computed styles of every element that shows. Runs in the page. */
function readLooks(): Looks {
  // Left out: second names for the same thing.
  const props = [...getComputedStyle(document.documentElement)].filter((p) => !/(^|-)(inline|block)(-|$)/.test(p));
  // useId() counts in the order the islands start.
  const GENERATED = /\bP\d+-\d+\b/g;
  const styles: string[][] = [];
  const index = new Map<string, number>();
  const read = (el: Element_, pseudo?: string) => {
    const cs = getComputedStyle(el, pseudo);
    if (pseudo && (cs.content === 'none' || cs.content === 'normal')) return -1;
    const values = props.map((p) => cs.getPropertyValue(p).replace(GENERATED, 'id'));
    const key = values.join('\n');
    let at = index.get(key);
    if (at === undefined) index.set(key, (at = styles.push(values) - 1));
    return at;
  };
  type Element_ = globalThis.Element;
  const paths = new Map<Element_, string>();
  const pathOf = (el: Element_): string => {
    let path = paths.get(el);
    if (path) return path;
    const tag = el.tagName.toLowerCase();
    if (!el.parentElement) path = tag;
    else if (el.id && !el.id.match(GENERATED) && document.getElementById(el.id) === el) path = `#${el.id}`;
    else {
      let n = 1;
      for (let s = el.previousElementSibling; s; s = s.previousElementSibling) if (s.tagName === el.tagName) n++;
      path = `${pathOf(el.parentElement)} > ${tag}[${n}]`;
    }
    paths.set(el, path);
    return path;
  };
  const elements: Looks['elements'] = {};
  for (const el of [document.documentElement, ...document.querySelectorAll('body, body *')]) {
    if (/^(script|style|template)$/i.test(el.tagName) || !el.checkVisibility()) continue;
    const name = el.tagName.toLowerCase() + [...el.classList].slice(0, 3).map((c) => `.${c}`).join('');
    elements[pathOf(el)] = [name, read(el), read(el, '::before'), read(el, '::after')];
  }
  return { props, styles, elements };
}

export interface Difference {
  element: string;
  property: string;
  before: string;
  after: string;
  /** An origin, on an element whose size differs too: a point in the box moves with it. */
  follows?: boolean;
}

/**
 * What differs, without what only follows from it: a colour also shows in every property that takes
 * currentcolor, and an inherited value in everything inside the element. A custom property shows in what reads it.
 */
export function compareLooks(a: Looks, b: Looks): Difference[] {
  const out: (Difference & { path: string })[] = [];
  const paths = [...new Set([...Object.keys(a.elements), ...Object.keys(b.elements)])];
  const at = new Map(b.props.map((p, i) => [p, i]));
  const add = (path: string, d: Difference) => out.push({ path, ...d });
  for (const path of paths) {
    const x = a.elements[path];
    const y = b.elements[path];
    const element = `${path}  (${(y ?? x)![0]})`;
    if (!x || !y) {
      add(path, { element, property: 'the element', before: x ? 'shown' : 'not there', after: y ? 'shown' : 'not there' });
      continue;
    }
    for (const [i, part] of [[1, ''], [2, '::before'], [3, '::after']] as const) {
      const p = a.styles[x[i]];
      const q = b.styles[y[i]];
      if (!p && !q) continue;
      if (!p || !q) {
        add(path + part, { element: element + part, property: 'the element', before: p ? 'shown' : 'not there', after: q ? 'shown' : 'not there' });
        continue;
      }
      const colour = a.props.indexOf('color');
      const [was, is] = [p[colour], q[at.get('color')!]];
      const resized = ['width', 'height'].some((size) => p[a.props.indexOf(size)] !== q[at.get(size) ?? -1]);
      a.props.forEach((property, n) => {
        if (property.startsWith('--')) return;
        const before = p[n]!;
        const after = q[at.get(property) ?? -1] ?? '';
        if (before === after || (property !== 'color' && was !== is && before === was && after === is)) return;
        add(path + part, { element: element + part, property, before, after, ...(resized && /^(transform|perspective)-origin$/.test(property) && { follows: true }) });
      });
    }
  }
  const same = (d: Difference) => `${d.property}\n${d.before}\n${d.after}`;
  const seen = new Set(out.map((d) => `${d.path}\n${same(d)}`));
  return out.filter((d) => {
    const parent = d.path.includes('::') ? d.path.split('::')[0]! : d.path.slice(0, d.path.lastIndexOf(' > '));
    return parent === d.path || !seen.has(`${parent}\n${same(d)}`);
  }).map(({ path: _, ...d }) => d);
}

/** Whether anyone could see a difference: drawing the same page twice moves some pixels by up to 11 of 255. */
const samePicture = (page: Page, a: Buffer, b: Buffer) => a.equals(b) || page.evaluate(async (pictures) => {
  const [x, y] = await Promise.all(pictures.map(async (data) => {
    const bitmap = await createImageBitmap(new Blob([Uint8Array.from(atob(data), (c) => c.charCodeAt(0))]));
    const canvas = new OffscreenCanvas(bitmap.width, bitmap.height).getContext('2d')!;
    canvas.drawImage(bitmap, 0, 0);
    return canvas.getImageData(0, 0, bitmap.width, bitmap.height);
  }));
  return x!.width === y!.width && x!.height === y!.height && x!.data.every((v, i) => Math.abs(v - y!.data[i]!) <= 24);
}, [a.toString('base64'), b.toString('base64')]);

/** Save the page as it is now in both themes, and compare it with `base` when there is one. */
export async function capture(page: Page, path: string, base: string | null): Promise<Difference[]> {
  const found: (Difference & { theme: Theme })[] = [];
  for (const theme of THEMES) {
    await page.evaluate(async (t) => {
      const root = document.documentElement;
      root.dataset.theme = root.dataset.themePref = root.style.colorScheme = t;
      await document.fonts.ready;
      await new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done)));
      for (const a of document.getAnimations()) try { a.finish(); } catch { a.cancel(); }
    }, theme);
    const looks = await page.evaluate(readLooks);
    save(`${path}-${theme}.json.gz`, looks);
    const picture = await page.screenshot({ path: `${path}-${theme}.png`, animations: 'disabled', fullPage: !(await page.locator('dialog[open]').count()) });
    if (!base) continue;
    const differences = compareLooks(load(`${base}-${theme}.json.gz`), looks);
    if (!differences.length && !(await samePicture(page, readFileSync(`${base}-${theme}.png`), picture)))
      differences.push({ element: 'the picture', property: 'pixels', before: `${base}-${theme}.png`, after: `${path}-${theme}.png` });
    found.push(...differences.map((d) => ({ ...d, theme })));
  }
  // The same in both themes is one difference.
  const text = (d: Difference) => JSON.stringify([d.element, d.property, d.before, d.after]);
  const themes = new Map<string, Theme[]>();
  for (const d of found) themes.set(text(d), [...(themes.get(text(d)) ?? []), d.theme]);
  return found.filter((d, i) => found.findIndex((o) => text(o) === text(d)) === i)
    .map(({ theme, ...d }) => (themes.get(text(d))!.length === THEMES.length ? d : { ...d, element: `[${theme}] ${d.element}` }));
}
