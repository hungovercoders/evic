// @ts-check
// Where the site is served, in one place. The default is evic.sh, at the
// root of its own domain; SITE_URL and SITE_BASE move a build elsewhere
// (under a path is SITE_URL=https://example.org SITE_BASE=/evic). The
// binary links here too: cli.DocsBase in internal/cli/errors.go must say
// the same, and a test in scripts/errdocs fails when the two differ.
export const site = process.env.SITE_URL ?? 'https://evic.sh';
const raw = process.env.SITE_BASE ?? '/';
/** The base path with a slash at each end: "/" or "/docs/". */
export const base = ('/' + raw.replace(/^\/+|\/+$/g, '') + '/').replace(/\/{2,}/g, '/');
/** The address of the site's root, with its trailing slash. */
export const root = new URL(base, site).href;
