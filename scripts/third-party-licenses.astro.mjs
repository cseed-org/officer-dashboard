// The web app's Astro config with the licence plugin, for server/Dockerfile.
import base from '../web/astro.config.mjs';
import licenses from './third-party-licenses.mjs';

export default { ...base, vite: { ...base.vite, plugins: [base.vite.plugins, licenses('/licenses/npm')] } };
