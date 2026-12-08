// @ts-check
// Where the site is served, in one place. The default is the repository's
// GitHub Pages address; SITE_URL and SITE_BASE move it (a domain of its
// own is SITE_URL=https://example.org SITE_BASE=/). The binary links here
// too: cli.DocsBase in internal/cli/errors.go must say the same, and a
// test in scripts/errdocs fails when the two differ.
export const site = process.env.SITE_URL ?? 'https://hungovercoders.github.io';
const raw = process.env.SITE_BASE ?? '/evic';
/** The base path with a slash at each end: "/" or "/evic/". */
export const base = ('/' + raw.replace(/^\/+|\/+$/g, '') + '/').replace(/\/{2,}/g, '/');
/** The address of the site's root, with its trailing slash. */
export const root = new URL(base, site).href;
