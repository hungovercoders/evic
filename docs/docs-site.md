# The docs site and the generated pages

`website/` is the user documentation: getting started, the cookbook,
the HTTP API, the `where` syntax, validation, the commands, the errors,
the contract for agents and scripts, the questions, the comparison, the
changelog, the privacy statement and the cheat sheet.
`docs/` is for working on evic. This page is the site's layout, the links
that depend on it, and how it is built and published.

## Layout

- Astro with Starlight. Pages are Markdown in `src/content/docs/`
  (`index.mdx` is MDX for its link cards, `getting-started.mdx` for its install tabs), the sidebar is
  `src/sidebar.mjs`, which `llms.txt` reads too. The look is apic.sh's in
  another colour: `src/styles/custom.css` puts one flat teal on
  Starlight's palette, sets headings and code in IBM Plex Mono (from
  `@fontsource/ibm-plex-mono`) and puts the logo's `<` before each
  section heading. The landing page's hero is a terminal written as
  HTML under the hero's image in `index.mdx`. `src/assets/logo.svg` is
  the mark in the header and the README, with `public/favicon.svg` a
  copy of it and `public/apple-touch-icon.png` it at 180px with square
  corners, for Safari's home-screen bookmarks; `scripts/shot/svg.go`
  holds the same window colours for the recordings.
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
- `robots.txt`, `llms.txt`, `llms-full.txt` (every page in one
  Markdown document) and each page as Markdown (`cli.md` beside `cli/`)
  are generated under `src/pages/`, the last three from `src/llms.ts`,
  so none can drift from the pages.
- `starlight-links-validator` fails the build on a broken internal link
  or anchor.
- `src/routeData.ts` adds the share tags Starlight does not write
  (`og:image`, the Twitter title, description and image) to every page;
  `public/og-image.png` is the 1200×630 image they point at.
- `src/components/Footer.astro` is Starlight's footer plus a one-line
  privacy statement linking `privacy.md`. Keep both true to the site: a
  third-party script, a form or an analytics snippet means updating
  them, and the privacy check reads the page for the host's name and a
  date.
- `public/_headers` is the template for the response headers Cloudflare
  sends, the Content-Security-Policy among them.
  `plugins/security-headers.mjs` writes the built copy into `dist/`: it
  fills in a hash of every inline script the build produced, and adds a
  `Link` header to each page naming its Markdown. It fails the build on
  a policy over 2,000 characters or more than 100 rules, both of which
  Cloudflare would drop without a word.
- `public/_redirects` sends the old address of a page that moved to its
  new one. A lesson's address is public, so renaming or renumbering one
  needs a line there for the page and one for its Markdown.
  [security/CSP_EXCEPTIONS.md](security/CSP_EXCEPTIONS.md) has the
  baseline and what a relaxation needs.
- `plugins/ec-focusable.mjs` builds every code block with
  `tabindex="0"`, so a keyboard can scroll it before Expressive Code's
  own script has run.

## The course

`src/content/docs/learn/` is the course, From zero to evic: an index and
one page per lesson, in the sidebar's **Learn** group.
[learn/_template.md](learn/_template.md) is the page every lesson is
copied from, with its rules. A fenced block that follows `<!-- learn -->`
is run by `task learn:check` (`scripts/learncheck`) against an `evic
demo` it starts, and one that follows `<!-- learn:background <url> -->`
is started beside it for the rest of its page; CI's `learn` job runs the
same. The check proves each command still works, not that the output
printed under it is still what evic says: `go run ./scripts/learncheck
-v` prints the real output to compare.

## The recordings

Each lesson has a tape and an episode, in `learn/` beside this page.
Nothing they produce is committed: both write under `dist/`.

- `task tapes` records the tapes in `learn/tapes/`, one per lesson: its
  terminal parts as a [VHS](https://github.com/charmbracelet/vhs) script, into
  `dist/tapes` with `scripts/tapes`. It runs `evic demo` on 4010 and
  gives each tape a scratch directory holding what its lesson has made
  by then, and the evic its lesson runs in a second terminal (the
  `setup` table in `scripts/tapes/main.go` names the lesson's blocks).
  It needs vhs, ttyd, ffmpeg, curl and jq, and apic for lesson 7 (on
  PATH, or `APIC` set). VHS strings take no backslash escapes: a command
  with both kinds of quote goes in backticks.
- `task episodes` builds each lesson's episode under `dist/episodes`
  with `scripts/episodes`, from its shot list in `learn/episodes/`: cards rendered by a chromium
  (`CHROMIUM` names one), terminal clips recorded like the tapes,
  push-ins, and captions from the lines the voice says, which time each
  shot. It writes the cut with and without captions, the SRT, the title,
  chapters, description, narration script and thumbnail.
  [learn/_episode-template.md](learn/_episode-template.md) has the
  conventions, and the two ways to add the voice (`VOICE=<directory>`,
  or `task episodes:voice`).
- `task tapes:check` and `task episodes:check` validate the tapes and
  shot lists with vhs alone and record nothing; CI's `tapes` job runs
  both. Tests in each script hold every lesson to having a tape and an
  episode, and every setup step to blocks its lesson really has, and
  every episode to the fingerprint its last build left in
  `learn/episodes/recorded.json`, so a stale video fails CI.

Both read the lessons' marked blocks through `scripts/internal/lessons`,
as `learncheck` does, and share `scripts/internal/record`. As root, in a
container, vhs needs `VHS_NO_SANDBOX=true`.

## The address

`website/site.mjs` states where the site is served: by default
`https://evic.sh/`, at the root of its own domain. `SITE_URL` and
`SITE_BASE` move a build elsewhere.

`cli.DocsBase` in `internal/cli/errors.go` must say the same, because the
binary links to the site: an error's `docs` field and hint, and the
skill's cheat sheet. A test in `scripts/errdocs` fails when the two
differ. To move the site again, change both defaults, the two hero links
in `index.mdx` (front matter cannot read `site.mjs`, so they spell the
base path out) and `published` in `src/routeData.ts`, then run `task
docs:errors`, `task skill` and `task example:init`.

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
  `CHANGELOG.md`, less its heading, its Unreleased section and any
  release above the one `website/released-version` names: the page
  lists what can be installed, so a line under Unreleased or a newly
  dated section leaves it alone. The same task sets the version the
  examples pin (`Pins` in `scripts/changelogdocs`: the package install,
  the verifying page and `setup-evic/README.md`) to the newest stable
  release at or below the published one. `release.yml`'s `docs` job
  runs `go run ./scripts/changelogdocs -publish <tag>` once a release
  is out, which moves `released-version` and regenerates both, and
  commits the result to `main`; editing a published section by hand
  still needs the task. An example reworded so its pin no longer
  matches fails the test until `Pins` is reworded too.

Each has a test that fails when the committed copy is stale, so `go test
./...` catches a forgotten run.

## Commands

- `task docs:install`, then `task docs` or `task docs:build`: install the
  site's npm packages (Node 22+), serve it locally, or build it into
  `website/dist`.
- `task docs:check` runs codespell, Vale and lychee as CI does. Vale
  (`.vale.ini`) fails on American spelling outside code spans, a
  miscapitalised term from `docs/.vale/styles/config/vocabularies/Evic`
  and a repeated word; lychee (`.lychee.toml`) fails on an external link
  that answers 404 or 410.

## Deploys

Cloudflare Workers Builds watches the repository and runs `npx wrangler
deploy` in `website/` (`wrangler.jsonc`, a static-assets Worker named
`evic` whose `build.command` runs `npm run build` first); `main` is
evic.sh and every pull request gets a preview URL. The Worker in the
Cloudflare dashboard must carry the same name and have `website` as its
root directory. `docs.yml` builds the site on each change to prove it,
and publishes nothing.

The site was at `hungovercoders.github.io/evic/` before any release, so
no released binary links there and nothing is kept at that address.

The slopstopper browser checks run on the site: on a pull request
against a build of their own, and on a schedule and after a deploy
against the deployed address ([ci.md](ci.md) has the suite).
