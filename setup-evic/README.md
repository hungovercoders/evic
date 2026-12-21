# setup-evic

A GitHub Action that installs a pinned
[evic](https://github.com/hungovercoders/evic) release, verified against
its published `checksums.txt`, and adds it to `PATH`. Linux, macOS and
Windows runners. With cosign on the runner (put
`sigstore/cosign-installer` before it), on Linux and macOS it also
checks that the release workflow signed those checksums.

```yaml
- uses: hungovercoders/apic/setup-apic@v0
- uses: hungovercoders/evic/setup-evic@v0
  with:
    version: v0.1.1 # or "latest", the default
- run: |
    evic serve --contracts ./asyncapi --quiet &
    curl --retry 20 --retry-connrefused --retry-delay 1 -fsS http://127.0.0.1:4010/v1/health
- run: apic test
```

| Input | Default | Meaning |
| --- | --- | --- |
| `version` | `latest` | The release tag to install. |
| `install-dir` | the tool cache | Where to put the binary, keyed by version and platform. |
| `token` | `github.token` | Resolves `latest` through the GitHub API without the unauthenticated rate limit. |

Outputs: `version`, the tag installed, and `path`, the directory holding
the binary. The `@v0` tag follows the newest 0.x release; pin a version
tag to hold one.

Wait for `/v1/health` to answer `200` before the tests run: an event
published before then may not be caught. With `--bus`, give the job AWS
credentials scoped as
[the commands page](../website/src/content/docs/cli.md#listening-on-a-bus) describes, and
stop evic with `SIGTERM`, not `SIGKILL`, so it removes its rule and
queue: a step that ends with `kill %1; wait` does.

## For agents

An AI agent running in the job gets the same tool: every evic command
takes `--json`, exits 0, 1 or 2 by outcome and never prompts. `evic
skill` prints the briefing it should read first, and `evic mcp` serves
what evic heard as MCP tools when the agent speaks MCP. `evic check
--format github` shows what is wrong with the contracts on the pull
request.
