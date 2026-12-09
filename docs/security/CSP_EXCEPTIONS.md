# CSP exceptions

GitHub Pages sends no response headers of the site's choosing, so the
site's Content-Security-Policy is a `<meta>` tag that
`website/plugins/meta-csp.mjs` writes into every built page, with a hash
of each inline script on that page. A page that needs to relax it (a
third-party embed, say) gets its own policy in that plugin and an entry
below, and `task ss:hygiene:csp-exceptions` fails when the two disagree.
The DAST gate reads this file too: a ZAP CSP finding on a path listed
here is reported but does not block.

`style-src 'unsafe-inline'` is site-wide, not an exception: Starlight sets
CSS custom properties through style attributes, which hashes cannot cover,
and `.zap/rules.tsv` accepts that one alert by reference. The same file
accepts the three alerts a `<meta>` policy cannot answer: the missing
header itself, the missing anti-clickjacking header and `frame-ancestors`.

## Exceptions

None. Every page carries the baseline policy.
