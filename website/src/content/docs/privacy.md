---
title: Privacy
description: What this site collects (nothing of its own), what GitHub keeps as the host, which other services the pages link to, and what the evic CLI sends.
---
evic holds the events it hears, which can carry personal data, so it is
worth being plain about what this site and the CLI do and do not know
about you.

## What this site collects

Nothing of its own. There are no accounts, forms, cookies or analytics
scripts. The site is a set of static pages whose only scripts are its own:
the theme picker, the sidebar and the search, which runs entirely in your
browser from an index built with the site. Fonts are your system's, not a
font service's, and no page loads anything from another origin.

## Hosting

The pages are served by [GitHub Pages](https://pages.github.com/). Like
any host, GitHub processes your IP address and browser details to deliver
each page, and keeps logs of requests for security and to run the service.
The maintainer cannot read those logs and has switched on no traffic
statistics of their own. GitHub's handling of that data is described in
its
[privacy statement](https://docs.github.com/en/site-policy/privacy-policies/github-general-privacy-statement).
Nothing from it is combined with anything else or used to identify you.

## Other services the pages link to

The pages link out, but they do not load anything from anywhere else.

- **GitHub.** The repository, the "edit this page" links, the releases and
  the install scripts on `raw.githubusercontent.com` that the install
  instructions fetch. The privacy statement above covers them.
- **apic.** [apic.sh](https://apic.sh/) is the site of the HTTP client
  evic has an integration for; it has
  [its own privacy page](https://apic.sh/privacy/).

## The evic CLI

`evic` connects only where you tell it to: the bus, cluster, server or
broker its flags and environment name, with the credentials those give it.
What it hears stays in memory on your machine, is served only on the
address it listens on, and is gone when it exits. It has no telemetry, no
update check and no crash reporting. Error messages and the `--json`
output carry links to this site, but the binary never fetches them. The
[security policy](https://github.com/hungovercoders/evic/blob/main/SECURITY.md)
has what evic holds and how to report a problem with it.

## Questions

Open an [issue](https://github.com/hungovercoders/evic/issues). This page
was last checked against the site's configuration on 9 December 2026.
