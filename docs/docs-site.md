# The docs site and the generated pages

`website/` is the user documentation: getting started, the cookbook,
the HTTP API, the `where` syntax, validation, the commands, the errors,
the contract for agents and scripts, the questions, the comparison, the
changelog and the cheat sheet.
`docs/` is for working on evic. This page is the site's layout, the links
that depend on it, and how it is built and published.

## Layout

- Astro with Starlight. Pages are Markdown in `src/content/docs/`
  (`index.mdx` is MDX for its link cards), the sidebar is
  `src/sidebar.mjs`, which `llms.txt` reads too. The look is apic.sh's:
  `src/styles/custom.css` puts the purple-to-pink identity on
  Starlight's palette, and `src/assets/logo.svg` is the mark in the
  header and the landing page's hero, with `public/favicon.svg` a copy
  of it.
- `public/assets/evic-demo.svg` is the animated terminal recording on
  the landing page and the README, with `evic-demo-poster.svg` its last
  frame. `task shots` (`scripts/shot`) writes both from a real `evic
  serve` and `evic tail`: it delivers events, asks about them over HTTP
  and draws what the terminal showed, coloured as evic colours it, so the picture cannot show output evic does not
  produce. Run it after changing what evic prints or answers; the cursor
  in it differs from run to run. `plugins/rehype-recordings.mjs` serves
  the poster under `prefers-reduced-motion` and lets the recording
  scroll sideways on a phone.
- `public/assets/evic-ui.svg` is the animated recording of `evic ui` on
  the landing page, and `evic-ui-poster.svg` its last frame, which
  `cli.md` shows as a still. `task shots` writes both from the UI's own
  model as it hears the recording's events and takes the keys a reader
  would press.
- Every page needs a `title:` and a one-line `description:` in its front
  matter, not an H1. The description is the page's summary in `llms.txt`
  and its meta description.
- Pages link to each other as `http-api.md#errors`, the way GitHub
  renders them; `plugins/remark-doc-links.mjs` turns that into the URL
  the site serves. `scripts/skilldocs` relies on the `.md` form. A link
  to anything outside the site is a full URL.
- `robots.txt` and `llms.txt` are generated under `src/pages/`, so
  neither can drift from the pages.
- `starlight-links-validator` fails the build on a broken internal link
  or anchor.

## The address

`website/site.mjs` states where the site is served: by default
`https://hungovercoders.github.io/evic/`, the repository's GitHub Pages
address. `SITE_URL` and `SITE_BASE` move a build elsewhere.

`cli.DocsBase` in `internal/cli/errors.go` must say the same, because the
binary links to the site: an error's `docs` field and hint, and the
skill's cheat sheet. A test in `scripts/errdocs` fails when the two
differ. To move the site to a domain of its own, change both defaults
and the two hero links in `index.mdx` (front matter cannot read
`site.mjs`, so they spell the base path out), then run `task docs:errors`
and `task skill`.

The page paths and heading anchors are a public contract for the same
reason: `errors/#e101` is in every released binary. Renaming a page or a
heading needs the same care as renaming a flag.

`docs/http-api.md` is a pointer to the page's new home. It stays because
`events.http` files already written by `evic init --apic` link to it.

## Generated pages

- `errors.md` is written whole by `task docs:errors` from the catalogue.
- The last section of `cli.md` is written by `task docs:cli` from the
  command tree.
- `task skill` copies `cheatsheet.md` into the skill, with absolute
  links.
- `changelog.md` is written whole by `task docs:changelog` from
  `CHANGELOG.md`, less its heading: a line added there needs the task
  run, and the test says so.

Each has a test that fails when the committed copy is stale, so `go test
./...` catches a forgotten run.

## Commands

- `task docs:install`, then `task docs` or `task docs:build`: install the
  site's npm packages (Node 22+), serve it locally, or build it into
  `website/dist`.
- `codespell` covers the pages with the rest of the tree.

## Publishing

`docs.yml` builds the site on every pull request that touches
`website/`, and on `main` publishes it to GitHub Pages. That needs Pages
switched on for the repository with "GitHub Actions" as its source
(Settings, Pages); until then the deploy job fails and the address
above answers 404. It has not run yet.

Unlike apic's site there is no Vale or lychee run, no share image and
no response headers of its own. Add them from apic's `website/` when they are wanted.
