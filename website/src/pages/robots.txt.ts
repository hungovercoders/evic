// robots.txt, generated at build time so the Sitemap pointer follows the
// site's address (site.mjs). Crawlers read robots.txt at the root of a
// host only, so under a base path this file is a courtesy; on a domain of
// its own it is the real thing.
import type { APIRoute } from 'astro';
import { root } from '../../site.mjs';

export const GET: APIRoute = () =>
	new Response(`User-agent: *\nAllow: /\n\nSitemap: ${root}sitemap-index.xml\n`, {
		headers: { 'Content-Type': 'text/plain; charset=utf-8' },
	});
