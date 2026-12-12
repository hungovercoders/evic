# Lesson 5: check events against their contracts. The terminal parts of the episode.
# Record it with `task tapes` (scripts/tapes), which runs evic demo on
# 127.0.0.1:4010, writes the files this lesson's marked blocks create into
# a scratch directory, starts the evic the lesson has in a second
# terminal, and runs vhs on every tape there; `task tapes:check`
# validates the syntax. Just this one:
#   go run ./scripts/tapes -only 05
Output docs/learn/tapes/05.gif
Set Shell "bash"
Set FontSize 16
Set Width 1200
Set Height 720
Set Theme "Catppuccin Mocha"
Set TypingSpeed 40ms

Type "curl -s 'http://127.0.0.1:4010/v1/events?where=id:demo-5' | jq -c '.events[0] | {type, valid, errors}'" Enter Sleep 5s
Type "clear" Enter
Type "cat asyncapi/shop.yaml" Enter Sleep 5s
Type "clear" Enter
Type `post() { curl -s -X POST http://127.0.0.1:4011/v1/ingest -H 'Content-Type: application/cloudevents+json' -d "$1"; echo; }` Enter Sleep 1s
Type `post '{"specversion":"1.0","id":"o-1","type":"OrderPlaced","source":"shop","data":{"orderId":"o-1","total":30,"currency":"GBP"}}'` Enter Sleep 2s
Type `post '{"specversion":"1.0","id":"o-2","type":"OrderPlaced","source":"shop","data":{"orderId":"o-2","total":"30"}}'` Enter Sleep 2s
Type `post '{"specversion":"1.0","id":"o-3","type":"OrderShipped","source":"shop","data":{"orderId":"o-1"}}'` Enter Sleep 2s
Type "clear" Enter
Type "curl -s http://127.0.0.1:4011/v1/events | jq -c '.events[] | {id, type, valid, errors}'" Enter Sleep 6s
Type "curl -s 'http://127.0.0.1:4011/v1/events?where=id:o-2' | jq -r '.events[0].errors[0].path'" Enter Sleep 3s
