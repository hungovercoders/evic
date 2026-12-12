# Lesson 2: catch your first event. The terminal parts of the episode.
# Record it with `task tapes` (scripts/tapes), which runs evic demo on
# 127.0.0.1:4010, writes the files this lesson's marked blocks create into
# a scratch directory, starts the evic the lesson has in a second
# terminal, and runs vhs on every tape there; `task tapes:check`
# validates the syntax. Just this one:
#   go run ./scripts/tapes -only 02
Output docs/learn/tapes/02.gif
Set Shell "bash"
Set FontSize 16
Set Width 1200
Set Height 720
Set Theme "Catppuccin Mocha"
Set TypingSpeed 40ms

Type `curl -s -X POST http://127.0.0.1:4011/v1/ingest -H 'Content-Type: application/cloudevents+json' -d '{"specversion":"1.0","id":"o-1","type":"OrderPlaced","source":"shop","data":{"orderId":"o-1","total":30}}'` Enter Sleep 3s
Type "curl -s 'http://127.0.0.1:4011/v1/events?type=OrderPlaced' | jq -c '.events[]'" Enter Sleep 5s
Type "clear" Enter
Type `curl -s -X POST http://127.0.0.1:4011/v1/ingest -H 'Content-Type: application/json' -H 'ce-specversion: 1.0' -H 'ce-id: o-2' -H 'ce-type: OrderPlaced' -H 'ce-source: shop' -d '{"orderId":"o-2","total":12}'` Enter Sleep 3s
Type `curl -s -X POST http://127.0.0.1:4011/v1/ingest -H 'Content-Type: application/json' -d '{"id":"7f3c","detail-type":"OrderShipped","source":"shop","time":"2026-12-10T10:00:00Z","detail":{"orderId":"o-1"}}'` Enter Sleep 3s
Type "clear" Enter
Type "curl -s http://127.0.0.1:4011/v1/events | jq -c '.events[] | {id, type, data}'" Enter Sleep 5s
Type `curl -s -X POST http://127.0.0.1:4011/v1/ingest -H 'Content-Type: application/json' -d '{"hello":"world"}'` Enter Sleep 5s
Type "curl -s http://127.0.0.1:4011/v1/events | jq .count" Enter Sleep 3s
