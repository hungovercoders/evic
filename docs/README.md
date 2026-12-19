# Working notes

What is here is for people and agents working on evic. What a user reads
is the documentation site under `website/`, and the rows below that
point there are its pages.
`AGENTS.md` at the root carries what most tasks need; this is the map of
everything else.

| When you are… | Do this |
| --- | --- |
| calling evic, or changing a route, a parameter, a response field, an error code or the `where` syntax | Read [http-api.md](../website/src/content/docs/http-api.md): the contract between evic and its callers, with examples |
| writing or reading a `where` condition, or changing how one is parsed or matched | Read [where.md](../website/src/content/docs/where.md): paths, how values compare, quoting and URL encoding |
| changing what `valid` and `errors` mean, or which AsyncAPI documents are read | Read [validation.md](../website/src/content/docs/validation.md): how an event finds its message and what each verdict means |
| adding or changing a command or a flag | Read [cli.md](../website/src/content/docs/cli.md): every command, its flags and what it prints; its last section is generated (`task docs:cli`) |
| adding an error, or wondering what a code means | Read [errors.md](../website/src/content/docs/errors.md): every error code, generated from `internal/cli/errors.go` by `task docs:errors`; never edit it by hand |
| after evic on one page, or changing what the skill's reference says | Read [cheatsheet.md](../website/src/content/docs/cheatsheet.md): the commands, the questions and the phrases; `task skill` copies it into the skill |
| changing a skill (`skills/*/SKILL.md`), adding one or writing an eval for one | Read [architecture.md](architecture.md): the skills and their tests, and [ci.md](ci.md#the-workflows) for how `task agent:eval` runs the evals |
| adding an adapter, a command or an envelope, or touching `--json` or an exit code | Read [architecture.md](architecture.md): the package map, an event's path through them, the adapter interface and what is planned next |
| changing how a bus is listened to, what an adapter does when its connection ends, or `--reconnect` | Read [adapters.md](adapters.md): each adapter on the wire, and how a stopped one is replaced without hiding what was missed |
| changing a workflow or a linter setting, adding a `//nolint`, or fixing a failing slopstopper check | Read [ci.md](ci.md): what CI runs, why each linter is on, and the quality suite's config |
| adding a dependency, or touching a licence or notices file | Read [licensing.md](licensing.md): the permissive-only rule and the notices generator |
| cutting a release, or changing the installers | Read [releasing.md](releasing.md): signing, SBOMs and the archive names the installers depend on |
| editing the site, a generated page or the address the binary links to | Read [docs-site.md](docs-site.md): the Astro layout, the link contract, the generators and how the site is published |
| writing or changing a lesson of the course | Read [learn/_template.md](learn/_template.md): the template every lesson is copied from, the rules it follows and how its commands are run in CI |
| recording a lesson's terminal parts, building its episode video, or changing what one shows or says | Read [learn/_episode-template.md](learn/_episode-template.md): the title, thumbnail and description conventions, the recording notes and the two ways to add the voice; the tapes are in `learn/tapes/` and the shot lists in `learn/episodes/` |
| relaxing the site's Content-Security-Policy for one page, or answering a CSP finding from DAST | Read [security/CSP_EXCEPTIONS.md](security/CSP_EXCEPTIONS.md): the baseline policy and the entry a relaxation needs |
| following an old link to `docs/http-api.md` | Read [http-api.md](http-api.md): a pointer to the page's home on the site, kept because written `events.http` files link to it |
