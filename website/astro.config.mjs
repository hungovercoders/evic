// @ts-check
import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';
import starlightLinksValidator from 'starlight-links-validator';
import { unified } from '@astrojs/markdown-remark';
import remarkDocLinks from './plugins/remark-doc-links.mjs';
import rehypeRecordings from './plugins/rehype-recordings.mjs';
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
				// The colour a phone's browser paints its own bar: Starlight's header
				// background in each scheme, so the bar does not sit as a pale strip
				// above a dark header.
				{ tag: 'meta', attrs: { name: 'theme-color', media: '(prefers-color-scheme: light)', content: '#f6f7f9' } },
				{ tag: 'meta', attrs: { name: 'theme-color', media: '(prefers-color-scheme: dark)', content: '#23262f' } },
			],
			social: [{ icon: 'github', label: 'GitHub', href: 'https://github.com/hungovercoders/evic' }],
			editLink: {
				baseUrl: 'https://github.com/hungovercoders/evic/edit/main/website/src/content/docs/',
			},
			customCss: ['./src/styles/custom.css'],
			// Internal links and anchors are checked at build time.
			plugins: [starlightLinksValidator()],
			// src/sidebar.mjs, which llms.txt also reads.
			sidebar,
		}),
	],
});
