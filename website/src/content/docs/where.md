---
title: The where syntax
description: "How a request picks events by what is in them: paths, how values compare, quoting and URL encoding."
---

How a request to evic picks events by what is in them. This is part of
the contract in [http-api.md](http-api.md): what a condition means does
not change within `/v1`, and `internal/filter/filter_test.go` and
`internal/server/contract_test.go` pin it.

```text
where=<path>:<value>
```

The path ends at the first colon outside brackets. Everything after it is
the value, further colons included, so a timestamp or an ARN needs no
escaping:

```text
where=data.settledAt:2026-12-07T10:00:00Z
where=data.rule:arn:aws:events:eu-west-2:123456789012:rule/settled
```

## Paths

A path starts with one of five names:

| Path | Is |
| --- | --- |
| `id`, `type`, `source`, `time` | The event's own fields, as the response shows them |
| `data` | The payload, with a path into it |
| `detail` | Another name for `data`, for those who think in EventBridge |

Beneath `data` the path is the subset of JSONPath that names one value,
written as apic writes a body path:

| Path | Selects |
| --- | --- |
| `data.customer.address.city` | A key, at any depth |
| `data.items[0].sku`, `data.items[-1].sku` | An array element, from the start or the end |
| `data["key.with.dots"]`, `data["a:b"]` | A key that holds a dot, a bracket or a colon |

Any other first name is `bad-where`: `where=paymentId:p-1` is a mistake
for `where=data.paymentId:p-1`, and says so.

## Values

A condition is an equality test against one scalar.

| The field is | It matches when |
| --- | --- |
| a string | the value is the same text, case included |
| a number | the value is the same number: `10.5`, `10.50` and `1.05e1` all match `10.5` |
| `true` or `false` | the value is `true` or `false` |
| `null` | the value is `null` |
| an object or an array | never |
| not there | never: a missing field is not `null` |

So `where=data.ref:42` matches both the number `42` and the string `"42"`.
To match only the string, quote the value: `where=data.ref:"42"`. A quoted
value is a JSON string, so `\"` and `\\` work inside it, and it never
matches a number, a boolean or `null`. An empty value (`where=data.note:`)
matches the empty string.

Several conditions are ANDed, with each other and with `type`:

```text
/v1/events?type=PaymentSettled&where=data.paymentId:p-1&where=data.currency:GBP
```

There is no OR and no operator but equality. If later versions add
`contains` or a pattern, they will arrive as new parameters: what
`where` means will not change.

## URL encoding

The query string is decoded once, as any query string is, before `where`
is read. `%20` and `+` are both a space; a literal `&`, `#`, `+` or `%` in
a value must be percent-encoded (`%26`, `%23`, `%2B`, `%25`). A colon may
be encoded or not.

```text
where=data.customer.name:Jo%20Bloggs
where=data.customer.name:Jo+Bloggs
```

**apic substitutes `{{variables}}` into a URL as they are**, without
encoding them. An id passes through untouched, but a value with a space in
it produces a request line the HTTP server refuses before evic sees it
(`400 Bad Request`, with no JSON body). For a value that comes from a
variable and may hold anything, use `POST /v1/events/search`
([http-api.md](http-api.md#search-the-same-query-in-a-body)), which takes
the same conditions in a JSON body and has no encoding to get wrong.
