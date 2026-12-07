/**
 * Dev server: serve a record's full-page link (`/events/<id>`, src/lib/records.ts) from its
 * list page, as the Go server does in production. The browser keeps the record's URL.
 */
import { recordAt } from '../src/lib/records.ts';

/** The list page's URL for a record path (query kept), or null. */
export function devRewrite(url) {
  const [path, query = ''] = url.split('?');
  const at = recordAt(path);
  return at ? `${at.route.list}${query ? `?${query}` : ''}` : null;
}

export default function records() {
  return {
    name: 'cseed-records',
    hooks: {
      'astro:config:setup': ({ updateConfig }) => {
        updateConfig({
          vite: {
            plugins: [{
              name: 'cseed-records',
              configureServer(server) {
                server.middlewares.use((req, _res, next) => {
                  const to = req.url && req.headers.accept?.includes('text/html') ? devRewrite(req.url) : null;
                  if (to) req.url = to;
                  next();
                });
              },
            }],
          },
        });
      },
    },
  };
}
