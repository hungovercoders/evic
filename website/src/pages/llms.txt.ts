// llms.txt (llmstxt.org): a Markdown map of the site for AI assistants,
// generated from the docs collection at build time so a new page is
// listed without anyone remembering to add it, in the sidebar's groups
// and order (src/llms.ts). Every page's `description:` is its summary
// here, and its link is to the page as Markdown ([...page].md.ts).
// llms-full.txt, beside it, is the pages themselves.
import type { APIRoute } from 'astro';
import { SUMMARY, docSections, markdownURL } from '../llms';
import { root } from '../../site.mjs';

export const GET: APIRoute = async () => {
	const lines = [
		'# evic',
		'',
		`> ${SUMMARY}`,
		'',
		`Every page of the evic documentation, grouped and ordered as the sidebar has them, each link to the page as Markdown (drop the .md, and index, for the page a person reads). The HTTP API page is the contract; the cheat sheet is evic on one page. All of them in one document: ${root}llms-full.txt`,
		'',
	];
	for (const { heading, pages } of await docSections()) {
		lines.push(`## ${heading}`, '');
		for (const page of pages) {
			const description = page.data.description ? `: ${page.data.description}` : '';
			lines.push(`- [${page.data.title}](${markdownURL(page.id)})${description}`);
		}
		lines.push('');
	}
	return new Response(lines.join('\n'), { headers: { 'Content-Type': 'text/plain; charset=utf-8' } });
};
