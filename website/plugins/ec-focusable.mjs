// An Expressive Code plugin: every code block's <pre> is built with
// tabindex="0". Expressive Code's own script adds it in the browser, to
// blocks wide enough to scroll, so a keyboard can scroll them; until that
// script has run the block is a scrollable region nothing can focus,
// which is what axe's scrollable-region-focusable rule reports, now and
// then, when it gets there first. Built in, there is no gap. The script
// still takes it off the blocks that do not scroll.

/** @param {any} node */
const mark = (node) => {
	if (node.type === 'element' && node.tagName === 'pre') {
		node.properties = { ...node.properties, tabIndex: 0 };
	}
	for (const child of node.children ?? []) mark(child);
};

/** @returns {import('@astrojs/starlight/expressive-code').ExpressiveCodePlugin} */
export default function focusable() {
	return {
		name: 'focusable',
		hooks: {
			postprocessRenderedBlock: ({ renderData }) => mark(renderData.blockAst),
		},
	};
}
