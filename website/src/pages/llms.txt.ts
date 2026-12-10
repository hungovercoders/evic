// llms.txt (llmstxt.org): a Markdown map of the site for AI assistants,
// generated from the docs collection at build time so a new page is
// listed without anyone remembering to add it, in the sidebar's groups
// and order. A page the sidebar does not list still appears, in a last
// group. Every page's `description:` is its summary here.
import type { APIRoute } from 'astro';
import { getCollection } from 'astro:content';
import { sidebarGroups } from '../sidebar.mjs';
import { root } from '../../site.mjs';

const pageURL = (id: string) => (id === 'index' ? root : `${root}${id}/`);

export const GET: APIRoute = async () => {
	const docs = await getCollection('docs', ({ data }) => !data.draft);
	const byId = new Map(docs.map((d) => [d.id, d]));
	const seen = new Set<string>();
	const take = (ids: string[]) =>
		ids.flatMap((id) => {
			const page = byId.get(id);
			if (!page || seen.has(id)) return [];
			seen.add(id);
			return [page];
		});
	const sections = sidebarGroups().map((group, i) => ({
		heading: group.label,
		pages: take(i === 0 ? ['index', ...group.slugs] : group.slugs),
	}));
	const rest = docs.filter((d) => !seen.has(d.id)).sort((a, b) => a.id.localeCompare(b.id));
	if (rest.length > 0) sections.push({ heading: 'Other pages', pages: rest });

	const lines = [
		'# evic',
		'',
		'> evic catches events and serves what it heard over HTTP, so a test can say that a command caused an event with any HTTP client. It listens on Amazon EventBridge, Amazon SNS, Kafka, NATS, RabbitMQ or a webhook, can stand in for a service by publishing events made from its AsyncAPI contracts (evic mock), and works with apic, which can assert on events in its features.',
		'',
		'Every page of the evic documentation, grouped and ordered as the sidebar has them. The HTTP API page is the contract; the cheat sheet is evic on one page.',
		'',
	];
	for (const { heading, pages } of sections) {
		if (pages.length === 0) continue;
		lines.push(`## ${heading}`, '');
		for (const page of pages) {
			const description = page.data.description ? `: ${page.data.description}` : '';
			lines.push(`- [${page.data.title}](${pageURL(page.id)})${description}`);
		}
		lines.push('');
	}
	return new Response(lines.join('\n'), { headers: { 'Content-Type': 'text/plain; charset=utf-8' } });
};
