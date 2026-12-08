// @ts-check
// The sidebar, in one place: astro.config.mjs hands it to Starlight, and
// llms.txt lists the pages in the same groups and the same order, so the
// map an agent reads cannot drift from the navigation a person sees.

export const sidebar = [
	{
		label: 'Start',
		items: [
			{ label: 'Getting started', slug: 'getting-started' },
			{ label: 'Cheat sheet', slug: 'cheatsheet' },
		],
	},
	{
		label: 'Reference',
		items: [
			{ label: 'The HTTP API', slug: 'http-api' },
			{ label: 'The where syntax', slug: 'where' },
			{ label: 'Validation', slug: 'validation' },
			{ label: 'Commands', slug: 'cli' },
			{ label: 'Errors', slug: 'errors' },
			{
				label: 'Changelog',
				link: 'https://github.com/hungovercoders/evic/blob/main/CHANGELOG.md',
				attrs: { target: '_blank' },
			},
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
