---
title: "The terminal UI"
description: "evic ui, the terminal UI: watch events arrive, see which break their contract, filter them and open one, with every key explained."
---
`evic ui` is `evic serve` with a screen. It listens as `serve` does and
answers the same HTTP API, so tests run against it unchanged; and it draws
what it hears: the events as they arrive, with the one under the cursor
opened beside them.

![evic ui with three events in its list, one marked as breaking its contract, and that event opened beside the list with its envelope, the contract error and its payload](assets/evic-ui-poster.svg)

```sh
evic ui                                    # events delivered to POST /v1/ingest
evic ui --contracts ./asyncapi             # and say which break their contract
evic ui --bus payments                     # an EventBridge bus
evic ui --kafka localhost:9092 --topic payments
evic demo --ui                             # a made-up service, nothing to set up
```

It takes the flags of `evic serve`, bar `--quiet`: see
[`evic ui`](cli.md#evic-ui) for each of them.

:::note[The one interactive command]
Every other evic command is non-interactive and supports `--json`. `evic
ui` is the exception: it refuses to start with [`E109`](errors.md#e109)
when its input or output is not a terminal or when `--json` is given.
Scripts and agents are never left waiting on a screen: `evic serve` does
the same listening, and `evic tail` prints each event as a line of JSON.
:::

## Try it with nothing to listen to

`evic demo --ui` runs a made-up payments service that delivers an event
every second and a half, checked against a built-in AsyncAPI contract, and
shows them on this screen. One event in six breaks its contract and one has
no contract, so every mark below turns up within a few seconds. Nothing is
written and nothing leaves the machine.

## The screen

The **header** says which evic this is, where its events come from and
where its HTTP API answers, then counts what it has heard:

| It says | Meaning |
|---|---|
| `12 heard` | Events caught since it started. |
| `2 invalid` | Of those, how many break their contract. |
| `1 unreadable` | Messages on the bus that could not be read as an event. |
| `1 gap` | Stretches in which the connection was down and events were missed (see [`--reconnect`](cli.md#evic-ui)). |
| `● live` | The cursor follows the newest event. |
| `‖ paused` | The cursor stays where you put it while events keep arriving. |
| `◌ reconnecting` | The connection to the bus ended and evic is trying again. |

The **list** has one line for each event: a mark, the time it was heard,
its type and its id.

| Mark | Meaning |
|---|---|
| `✓` | The payload matches its contract. |
| `✗` | The payload breaks its contract. |
| `·` | No contract covers this type, or evic was started without `--contracts`. |

The list keeps as many events as `--buffer` allows, a thousand unless you
say otherwise, and drops the oldest first. Before anything has arrived it
says how to deliver an event, or which bus it is listening on.

The **detail** is the event under the cursor: its type, id, source and
time; what its contract says of it, with each error and the path it is at
when it breaks one; its payload, indented and coloured; and the `curl`
command that asks evic for events of that type. What `valid` and the errors
mean is on the [validation](validation.md) page.

On a terminal 100 columns wide or more the detail sits beside the list;
on a narrower one it sits under it.

## Keys

| Key | Action |
|---|---|
| <kbd>↑</kbd>/<kbd>k</kbd>, <kbd>↓</kbd>/<kbd>j</kbd> | Move between events |
| <kbd>pgup</kbd>, <kbd>pgdn</kbd>/<kbd>space</kbd> | Move a page |
| <kbd>g</kbd>/<kbd>home</kbd>, <kbd>G</kbd>/<kbd>end</kbd> | The oldest and the newest event |
| <kbd>/</kbd> | Filter the list; <kbd>enter</kbd> applies it, <kbd>esc</kbd> cancels, <kbd>ctrl+u</kbd> empties the line |
| <kbd>i</kbd> | Show only events that break their contract, and all of them again |
| <kbd>f</kbd> | Stop and start following the newest event |
| <kbd>tab</kbd>/<kbd>enter</kbd> | Move to the detail to scroll it with the same keys, and back to the list |
| <kbd>esc</kbd> | Leave the detail, or clear the filter |
| <kbd>q</kbd>, <kbd>ctrl+c</kbd> | Quit |

## Filtering

<kbd>/</kbd> takes either of two things:

- **Text**, which an event's type, source or id must hold, whatever its
  case: `settled` shows `PaymentSettled`.
- **A `where` condition**, when what you typed has a colon in it and reads
  as one: `data.paymentId:p-1` shows the events whose payload has that
  value. It is the syntax the HTTP API takes, described on the
  [where](where.md) page.

The footer says which of the two is in force and how many events it lets
through, such as `showing 3 of 40 · where data.paymentId:p-1`. <kbd>i</kbd>
combines with either.

## How it behaves

- **It follows the newest event** until you move off it. Moving up pauses,
  so the event you are reading stays under the cursor while more arrive;
  moving back down to the newest, or <kbd>f</kbd>, follows again.
- **Tests can run against it.** The HTTP API is `serve`'s, at the address
  in the header, so `apic run` or `curl` in a second terminal asks it what
  it heard while you watch.
- **A lost connection ends it**, as it ends `serve`, unless `--reconnect`
  says how long to keep trying. While it is away the header says
  `reconnecting`, and what was missed is counted as a gap.
- **Colour follows the terminal.** With `NO_COLOR` set, or `TERM=dumb`, it
  draws without colour and marks the line under the cursor with `>`.
- **Quitting cleans up.** <kbd>q</kbd> stops the listening, removes what
  evic made on the bus (a temporary queue, a subscription) and gives the
  terminal back as it was.

## If it will not start

- `E109`, "needs a terminal", means its input or output is a pipe, a file
  or a CI job, or `--json` was given. Run it in a terminal, or use `evic
  serve`, or `evic tail` for JSON lines.
- On Windows it runs in Windows Terminal, PowerShell and `cmd.exe`. Git
  Bash's mintty needs `winpty evic ui`.
- Any other error is the one `evic serve` would give with the same flags:
  see [errors](errors.md).

:::note[About the screenshot]
The picture at the top is not a drawing. `task shots` runs evic, delivers
real events to it, drives the UI through the keys above and renders the
frames it produces as SVG, so what the docs show is what the terminal
shows. The moving picture on the [home page](index.mdx) is made the same
way.
:::
