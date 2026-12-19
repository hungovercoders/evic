// Every page as Markdown, at its own address with .md on the end
// (cli/ is cli.md, the landing page is index.md): for an agent that
// wants one page rather than the whole manual llms-full.txt carries.
// It is generated from the docs collection at build time, with the
// conversion llms-full.txt uses (src/llms.ts), so it cannot drift from
// the page; llms.txt links to these, each page's head names its own, and
// the links between pages stay in Markdown.
import type { APIRoute, GetStaticPaths } from 'astro';
import { docSections, markdownURL, pageMarkdown, pageURL } from '../llms';

export const getStaticPaths: GetStaticPaths = async () =>
	(await docSections()).flatMap(({ pages }) => pages.map((page) => ({ params: { page: page.id }, props: { page } })));

export const GET: APIRoute = ({ props }) => {
	const { page } = props;
	const lines = [`# ${page.data.title}`, '', `URL: ${pageURL(page.id)}`];
	if (page.data.description) lines.push('', page.data.description);
	lines.push('', pageMarkdown(page, markdownURL), '');
	return new Response(lines.join('\n'), { headers: { 'Content-Type': 'text/markdown; charset=utf-8' } });
};
