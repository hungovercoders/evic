// llms-full.txt (llmstxt.org): every page of the site as one Markdown
// document, for an agent that wants the whole manual in a single fetch
// rather than a page at a time. It is generated from the docs collection
// at build time, like llms.txt and in the same order (src/llms.ts). Each
// page starts with its title, its address and its description; the body
// is the page's source as plain Markdown, with the links pages write to
// each other rewritten to the addresses the site serves.
import type { APIRoute } from 'astro';
import { SUMMARY, docSections, markdownURL, pageMarkdown, pageURL } from '../llms';
import { root } from '../../site.mjs';

export const GET: APIRoute = async () => {
	const lines = [
		'# evic',
		'',
		`> ${SUMMARY}`,
		'',
		`Every page of the evic documentation in one document, in the sidebar's order. The short index is at ${root}llms.txt.`,
		'',
	];
	for (const { pages } of await docSections()) {
		for (const page of pages) {
			lines.push('---', '', `# ${page.data.title}`, '', `URL: ${pageURL(page.id)}`, `Markdown: ${markdownURL(page.id)}`);
			if (page.data.description) lines.push('', page.data.description);
			lines.push('', pageMarkdown(page), '');
		}
	}
	return new Response(lines.join('\n'), { headers: { 'Content-Type': 'text/plain; charset=utf-8' } });
};
