// Pages link to each other the way they do on GitHub, `http-api.md#errors`.
// This rewrites those to the URLs the site serves, under its base path:
// `/evic/http-api/#errors`. scripts/skilldocs in the repository root relies
// on the `.md` form to make the skill's links absolute, and the links work
// when the pages are read on GitHub, so keep writing them that way. A
// link out of the content directory (`../../../../README.md`) is left
// alone: there is no page for it, and the build's link check says so.
import path from 'node:path';
import { visit } from 'unist-util-visit';

const contentRoot = path.resolve('src/content/docs');

export default function remarkDocLinks({ base = '/' } = {}) {
	return (tree, file) => {
		const from = path.dirname(path.relative(contentRoot, file.path));
		visit(tree, ['link', 'image', 'definition'], (node) => {
			const url = node.url;
			if (!url || /^(?:[a-z]+:|\/|#)/i.test(url)) return;
			const [target, hash = ''] = url.split('#');
			const resolved = path.posix.normalize(path.posix.join(from, target));
			if (resolved.startsWith('..')) return;
			let page = resolved;
			if (/\.mdx?$/.test(resolved)) {
				page = resolved.replace(/\.mdx?$/, '');
				if (page === 'index') page = '';
				else if (page.endsWith('/index')) page = page.slice(0, -'index'.length);
				else page += '/';
			}
			node.url = base + page + (hash ? '#' + hash : '');
		});
	};
}
