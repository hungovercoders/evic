// What llms.txt and llms-full.txt (src/pages/) share: the docs pages
// grouped and ordered as the sidebar has them, and a page's body as plain
// Markdown with links an agent can follow.
import { getCollection, type CollectionEntry } from 'astro:content';
import { sidebarGroups } from './sidebar.mjs';
import { root } from '../site.mjs';

export const SUMMARY =
	'evic catches events and serves what it heard over HTTP, so a test can say that a command caused an event with any HTTP client. It listens on Amazon EventBridge, Amazon SNS, Kafka, NATS, RabbitMQ or a webhook, can stand in for a service by publishing events made from its AsyncAPI contracts (evic mock), and works with apic, which can assert on events in its features.';

type Doc = CollectionEntry<'docs'>;

/**
 * The pages in the sidebar's groups and order, the landing page first. A
 * page the sidebar does not list still appears, in a last group, so one
 * added without a sidebar entry is never dropped.
 */
export async function docSections(): Promise<Array<{ heading: string; pages: Doc[] }>> {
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
	return sections.filter((s) => s.pages.length > 0);
}

/** The address the site serves a page at. */
export const pageURL = (id: string) => (id === 'index' ? root : `${root}${id}/`);

/** The address of the same page as Markdown (src/pages/[...page].md.ts). */
export const markdownURL = (id: string) => `${root}${id}.md`;

/**
 * A page's source as plain Markdown. Pages link to each other as
 * `cli.md#anchor`, relative to their own file; each becomes the address
 * the site serves (or what `link` makes of the page's id, which is how a
 * page served as Markdown links to its neighbours as Markdown), and so
 * does a picture under `assets/`. Two pages are MDX: their components
 * become the Markdown they stand for.
 */
export function pageMarkdown(page: Doc, link: (id: string) => string = pageURL): string {
	const file = page.filePath ?? page.id;
	let body = page.body ?? '';
	if (file.endsWith('.mdx')) body = mdxToMarkdown(body);
	const rel = file.replace(/^.*?src\/content\/docs\//, '');
	const dir = rel.includes('/') ? rel.slice(0, rel.lastIndexOf('/') + 1) : '';
	const resolve = (target: string) => new URL(dir + target, 'https://x/').pathname.slice(1);
	return body
		.replace(/\]\(([^)\s:]+?\.mdx?)(#[^)]*)?\)/g, (_, target: string, hash = '') => {
			const id = resolve(target)
				.replace(/\.mdx?$/, '')
				.replace(/(^|\/)index$/, '');
			return `](${link(id === '' ? 'index' : id)}${hash})`;
		})
		.replace(/\]\(((?:\.\.\/)*assets\/[^)\s]+)\)/g, (_, target: string) => `](${root}${resolve(target)})`)
		.trim();
}

const attr = (tag: string, name: string) => tag.match(new RegExp(`\\b${name}="([^"]*)"`))?.[1] ?? '';

/**
 * The Starlight components the MDX pages use, as Markdown: a tab becomes
 * a bold label over its content, a link card a list item, and the
 * imports, wrappers and MDX comments go. A component this does not know is left as it is, so a new one
 * shows in the output rather than vanishing.
 */
function mdxToMarkdown(body: string): string {
	return body
		.replace(/^import\s.*$/gm, '')
		.replace(/\{\/\*[\s\S]*?\*\/\}/g, '')
		.replace(/^<\/?(Tabs|CardGrid)>\s*$/gm, '')
		.replace(/^<\/TabItem>\s*$/gm, '')
		.replace(/^<TabItem\b[^>]*>\s*$/gm, (tag) => `**${attr(tag, 'label')}:**`)
		.replace(/^\s*<LinkCard\b.*\/>\s*$/gm, (tag) => {
			const path = tag.match(/href=\{base \+ '([^']*)'\}/)?.[1];
			const href = path === undefined ? attr(tag, 'href') : root + path;
			return `- [${attr(tag, 'title')}](${href}): ${attr(tag, 'description')}`;
		})
		.replace(/\n{3,}/g, '\n\n');
}
