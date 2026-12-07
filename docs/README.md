# Working notes

What is here is for people and agents working on evic, with one exception:
[http-api.md](http-api.md) is also the reference for anyone calling evic.
`AGENTS.md` at the root carries what most tasks need; this is the map of
everything else.

| When you are… | Do this |
| --- | --- |
| calling evic, or changing a route, a parameter, a response field, an error code or the `where` syntax | Read [http-api.md](http-api.md): the contract between evic and its callers, with examples |
| adding an adapter, a command or an envelope, or touching `--json` or an exit code | Read [architecture.md](architecture.md): the package map, an event's path through them, the adapter interface and what is planned next |
| changing a workflow or a linter setting, or adding a `//nolint` | Read [ci.md](ci.md): what CI runs and why each linter is on |
| adding a dependency, or touching a licence or notices file | Read [licensing.md](licensing.md): the permissive-only rule and the notices generator |
| cutting a release, or changing the installers | Read [releasing.md](releasing.md): signing, SBOMs and the archive names the installers depend on |
