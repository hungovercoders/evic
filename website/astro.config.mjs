// @ts-check
import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';
import starlightLinksValidator from 'starlight-links-validator';
import { unified } from '@astrojs/markdown-remark';
import remarkDocLinks from './plugins/remark-doc-links.mjs';
import rehypeRecordings from './plugins/rehype-recordings.mjs';
import focusable from './plugins/ec-focusable.mjs';
import securityHeaders from './plugins/security-headers.mjs';
import { sidebar } from './src/sidebar.mjs';
import { site, base } from './site.mjs';

// The page paths and heading anchors here are a public contract: the
// binary's error hints, the skill's cheat sheet and events.http files in
// other people's repositories link to them (see docs/docs-site.md).
// Renaming a page or a heading needs the same care as renaming a flag.
export default defineConfig({
	site,
	base,
	trailingSlash: 'always',
	markdown: {
		processor: unified({
			remarkPlugins: [[remarkDocLinks, { base }]],
			rehypePlugins: [[rehypeRecordings, { base }]],
		}),
	},
	integrations: [
		starlight({
			title: 'evic',
			description:
				'evic catches events and serves what it heard over HTTP, so a test can say that a command caused an event.',
			logo: { src: './src/assets/logo.svg' },
			favicon: '/favicon.svg',
			head: [
				{ tag: 'link', attrs: { rel: 'alternate', type: 'text/plain', title: 'llms.txt', href: base + 'llms.txt' } },
				{ tag: 'link', attrs: { rel: 'alternate', type: 'text/plain', title: 'llms-full.txt', href: base + 'llms-full.txt' } },
				// Safari's home-screen bookmarks and some link previews want a PNG;
				// public/apple-touch-icon.png is the logo at 180px with square
				// corners, since iOS masks its own.
				{ tag: 'link', attrs: { rel: 'apple-touch-icon', sizes: '180x180', href: base + 'apple-touch-icon.png' } },
				// The colour a phone's browser paints its own bar: Starlight's header
				// background in each scheme, so the bar does not sit as a pale strip
				// above a dark header.
				{ tag: 'meta', attrs: { name: 'theme-color', media: '(prefers-color-scheme: light)', content: '#eef4f4' } },
				{ tag: 'meta', attrs: { name: 'theme-color', media: '(prefers-color-scheme: dark)', content: '#161b1c' } },
			],
			social: [{ icon: 'github', label: 'GitHub', href: 'https://github.com/hungovercoders/evic' }],
			editLink: {
				baseUrl: 'https://github.com/hungovercoders/evic/edit/main/website/src/content/docs/',
			},
			customCss: ['./src/styles/custom.css'],
			// Code blocks a keyboard can scroll from the first paint (plugins/ec-focusable.mjs).
			expressiveCode: { plugins: [focusable()] },
			// Starlight's footer plus the privacy line (src/components/Footer.astro).
			components: { Footer: './src/components/Footer.astro' },
			// Internal links and anchors are checked at build time. The hero's
			// links are written for the root and moved by src/routeData.ts in a
			// build under a base path, where the validator cannot follow them.
			plugins: [starlightLinksValidator({ exclude: base === '/' ? [] : ['/getting-started/', '/http-api/'] })],
			routeMiddleware: './src/routeData.ts',
			// src/sidebar.mjs, which llms.txt also reads.
			sidebar,
		}),
		// Last, so it hashes the scripts of the pages as they are published
		// and writes dist/_headers from public/_headers.
		securityHeaders(),
	],
});
