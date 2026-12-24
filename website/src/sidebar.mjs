// @ts-check
// The sidebar, in one place: astro.config.mjs hands it to Starlight, and
// llms.txt lists the pages in the same groups and the same order, so the
// map an agent reads cannot drift from the navigation a person sees.

export const sidebar = [
	{
		label: 'Start',
		items: [
			{ label: 'Getting started', slug: 'getting-started' },
			{ label: 'Terminal UI', slug: 'tui' },
			{ label: 'Cheat sheet', slug: 'cheatsheet' },
		],
	},
	{
		label: 'Learn',
		collapsed: true,
		items: [
			{ label: 'From zero to evic', slug: 'learn' },
			{ label: '1. What evic is', slug: 'learn/01-what-is-evic' },
			{ label: '2. Your first event', slug: 'learn/02-first-event' },
			{ label: '3. Precise questions', slug: 'learn/03-asking' },
			{ label: '4. What did not happen', slug: 'learn/04-absent' },
			{ label: '5. Contracts', slug: 'learn/05-contracts' },
			{ label: '6. A real bus', slug: 'learn/06-buses' },
			{ label: '7. From apic', slug: 'learn/07-apic' },
			{ label: '8. Mock a publisher', slug: 'learn/08-mock' },
			{ label: '9. Work with agents', slug: 'learn/09-agents' },
			{ label: '10. In a pipeline', slug: 'learn/10-ci' },
		],
	},
	{
		label: 'Guides',
		items: [
			{ label: 'The HTTP API', slug: 'http-api' },
			{ label: 'The where syntax', slug: 'where' },
			{ label: 'Validation', slug: 'validation' },
			{ label: 'Cookbook', slug: 'cookbook' },
			{ label: 'For agents and scripts', slug: 'agents' },
		],
	},
	{
		label: 'Reference',
		items: [
			{ label: 'Commands', slug: 'cli' },
			{ label: 'Errors', slug: 'errors' },
			{ label: 'Changelog', slug: 'changelog' },
			{ label: 'FAQ', slug: 'faq' },
			{ label: 'evic and the alternatives', slug: 'comparison' },
			{ label: 'Verifying a release', slug: 'verifying' },
			{ label: 'Licence', slug: 'licence' },
			{ label: 'Privacy', slug: 'privacy' },
			{
				label: 'Architecture',
				link: 'https://github.com/hungovercoders/evic/blob/main/docs/architecture.md',
				attrs: { target: '_blank' },
			},
		],
	},
];

/**
 * The page slugs under one sidebar entry, in sidebar order. External
 * links have no page here, so they are left out.
 * @param {any} entry
 * @returns {string[]}
 */
const slugsOf = (entry) => (entry.slug ? [entry.slug] : (entry.items ?? []).flatMap(slugsOf));

/** @returns {Array<{ label: string, slugs: string[] }>} */
export const sidebarGroups = () => sidebar.map((group) => ({ label: group.label, slugs: slugsOf(group) }));
