// Writes a Content-Security-Policy into every built page as a <meta> tag.
// GitHub Pages sends no response headers of the site's choosing, so the
// page has to carry the policy itself. script-src lists a hash of each
// inline <script> on that page (Starlight's theme, search and sidebar
// scripts), so the policy allows exactly those and no other inline
// script, without 'unsafe-inline'. Styles keep 'unsafe-inline': Starlight
// sets CSS custom properties through style attributes, which hashes
// cannot cover. 'wasm-unsafe-eval' is for Pagefind, the search index.
//
// A <meta> policy cannot say frame-ancestors, and no header means no
// X-Frame-Options either: .zap/rules.tsv accepts the scanner's alerts for
// exactly those, and docs/docs-site.md says so.
import { createHash } from 'node:crypto';
import { readdir, readFile, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const INLINE_SCRIPT = /<script(?:\s[^>]*)?>([\s\S]*?)<\/script>/g;

/** @param {string} dir @returns {Promise<string[]>} */
async function htmlFiles(dir) {
	const out = [];
	for (const entry of await readdir(dir, { withFileTypes: true })) {
		const full = join(dir, entry.name);
		if (entry.isDirectory()) out.push(...(await htmlFiles(full)));
		else if (entry.name.endsWith('.html')) out.push(full);
	}
	return out;
}

/** @param {string} html @returns {string[]} */
function inlineScriptHashes(html) {
	const hashes = new Set();
	for (const match of html.matchAll(INLINE_SCRIPT)) {
		const openTag = match[0].slice(0, match[0].indexOf('>') + 1);
		if (/\ssrc=/.test(openTag)) continue;
		hashes.add(`'sha256-${createHash('sha256').update(match[1], 'utf8').digest('base64')}'`);
	}
	return [...hashes].sort();
}

/** @param {string[]} hashes */
export const policy = (hashes) =>
	[
		"default-src 'self'",
		["script-src 'self' 'wasm-unsafe-eval'", ...hashes].join(' '),
		"style-src 'self' 'unsafe-inline'",
		"img-src 'self' data:",
		"font-src 'self'",
		"connect-src 'self'",
		"object-src 'none'",
		"base-uri 'self'",
		"form-action 'self'",
	].join('; ');

/** @returns {import('astro').AstroIntegration} */
export default function metaCSP() {
	return {
		name: 'meta-csp',
		hooks: {
			'astro:build:done': async ({ dir, logger }) => {
				const files = await htmlFiles(fileURLToPath(dir));
				for (const file of files) {
					const html = await readFile(file, 'utf8');
					const at = html.indexOf('<head>');
					if (at < 0) throw new Error(`${file} has no <head> to carry the Content-Security-Policy`);
					const tag = `<meta http-equiv="Content-Security-Policy" content="${policy(inlineScriptHashes(html))}">`;
					await writeFile(file, html.slice(0, at + 6) + tag + html.slice(at + 6));
				}
				logger.info(`a <meta> Content-Security-Policy written into ${files.length} page(s)`);
			},
		},
	};
}
