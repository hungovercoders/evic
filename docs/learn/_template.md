---
title: "Writing a lesson"
description: "Lesson N: one sentence on what the reader can do after it."
---
This page is the template every lesson in the course is copied from, and
the rules a lesson follows. Copy it to
`website/src/content/docs/learn/<NN>-<slug>.md`, keep the `title:` front
matter (a lesson has no H1), rewrite the `description:` as one sentence
starting `Lesson N:` (it is the page's meta description and its summary
in `llms.txt`), replace each section, add the page to the **Learn** group
of the sidebar in `website/src/sidebar.mjs` and to the syllabus in
`learn/index.md`. Collapsible blocks are `<details>` with a `<summary>`;
the lessons already there show them.

## The rules

- **Second person, present tense.** "You run", not "we will run".
- **One concept per lesson.** If a step needs a second idea explained,
  that idea is its own lesson, or it belongs in Going further.
- **Every command is copy-pasteable and shows its output.** A reader
  compares what they see with what the page shows; never make them
  guess. Paste real output: `go run ./scripts/learncheck -v` prints what
  each block printed.
- **Every step runs against `evic demo`** unless the lesson needs an evic
  of its own, which listens on `127.0.0.1:4011` so the demo can stay up.
  Nobody gets stuck needing a bus.
- **Mark runnable blocks** with an HTML comment on the line before the
  fence, `<!-- learn -->`. CI extracts those blocks, starts `evic demo`
  in a scratch directory and runs them in order with `sh -e`, so a
  lesson cannot rot. Run the check yourself with `task learn:check`.
- **Mark what the reader runs in a second terminal** with
  `<!-- learn:background <url> -->`: the block is started, waited for
  until the URL answers `200`, and stopped when the page ends. Its
  command must be one line the shell can `exec`.
- **Leave unmarked** what needs a broker, Docker, an editor or the
  terminal UI, and the block that tells the reader to start `evic demo`:
  the harness has started it already, and a second one would fight it
  for the port.
- **Nothing may depend on an id, a time or a cursor**: they differ on
  every run. The demo's payment ids (`p-1000`, `p-1001`) and event ids
  (`demo-1` to `demo-6` for the first round) are the same every time.
- **The checkpoint is one command** whose output settles whether the
  lesson took. Make it the last runnable block.
- **A lesson has a tape and an episode.** Tests fail without one of
  each, named by the lesson's number, in `tapes/` and `episodes/` beside
  this file, and when one
  names a marked block by a number the page no longer has: after adding,
  removing or reordering marked blocks, check the `setup` steps that
  count them (`task tapes:check`, `task episodes:check`, and
  [_episode-template.md](_episode-template.md)).

The rest of this page is the template.

---

**Goal.** One sentence: what you can do when you finish.

## You will need

- `evic demo` running (link lesson 1, as `01-what-is-evic.md`), `curl` and `jq`

## Steps

### 1. Do the first thing

Say what the reader is about to do and why, in a sentence. Then the
command, marked:

    <!-- learn -->
    ```sh
    curl -s http://127.0.0.1:4010/v1/health
    ```

Then what they should see, trimmed to the lines that matter.

### 2. Do the next thing

Each step ends with something the reader can see change. Point at it.

## Checkpoint

One command, one expected result. If it matches, the lesson took.

## Exercise

One task that uses what the lesson taught with a small twist. No new
concepts.

<details>
<summary>Solution</summary>

The solution, as a command with its output, and a line on why it works.

</details>

## Going further

- The reference page this lesson skimmed, linked as `../http-api.md`,
  the way the site's pages link each other from a subdirectory
