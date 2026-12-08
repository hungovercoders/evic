# Working notes

What is here is for people and agents working on evic, with one exception:
[http-api.md](http-api.md) is also the reference for anyone calling evic.
`AGENTS.md` at the root carries what most tasks need; this is the map of
everything else.

| When you are… | Do this |
| --- | --- |
| calling evic, or changing a route, a parameter, a response field, an error code or the `where` syntax | Read [http-api.md](http-api.md): the contract between evic and its callers, with examples |
| writing or reading a `where` condition, or changing how one is parsed or matched | Read [where.md](where.md): paths, how values compare, quoting and URL encoding |
| changing what `valid` and `errors` mean, or which AsyncAPI documents are read | Read [validation.md](validation.md): how an event finds its message and what each verdict means |
| adding or changing a command or a flag | Read [cli.md](cli.md): every command, its flags and what it prints; its last section is generated (`task docs:cli`) |
| adding an error, or wondering what a code means | Read [errors.md](errors.md): every error code, generated from `internal/cli/errors.go` by `task docs:errors`; never edit it by hand |
| after evic on one page, or changing what the skill's reference says | Read [cheatsheet.md](cheatsheet.md): the commands, the questions and the phrases; `task skill` copies it into the skill |
| adding an adapter, a command or an envelope, or touching `--json` or an exit code | Read [architecture.md](architecture.md): the package map, an event's path through them, the adapter interface and what is planned next |
| changing a workflow or a linter setting, adding a `//nolint`, or fixing a failing slopstopper check | Read [ci.md](ci.md): what CI runs, why each linter is on, and the quality suite's config |
| adding a dependency, or touching a licence or notices file | Read [licensing.md](licensing.md): the permissive-only rule and the notices generator |
| cutting a release, or changing the installers | Read [releasing.md](releasing.md): signing, SBOMs and the archive names the installers depend on |
