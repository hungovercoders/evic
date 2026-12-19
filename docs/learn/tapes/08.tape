# Lesson 8: mock a publisher, and work with agents. The terminal parts of the episode.
# Record it with `task tapes` (scripts/tapes), which runs evic demo on
# 127.0.0.1:4010, writes the files this lesson's marked blocks create into
# a scratch directory, starts the evic the lesson has in a second
# terminal, and runs vhs on every tape there; `task tapes:check`
# validates the syntax. Just this one:
#   go run ./scripts/tapes -only 08
Output docs/learn/tapes/08.gif
Set Shell "bash"
Set FontSize 16
Set Width 1200
Set Height 720
Set Theme "Catppuccin Mocha"
Set TypingSpeed 40ms

Type "curl -s http://127.0.0.1:4011/v1/mock | jq -c '.types[]'" Enter Sleep 4s
Type `curl -s -d '{"type":"OrderPlaced","data":{"orderId":"o-77"}}' http://127.0.0.1:4011/v1/mock | jq -c .event.data` Enter Sleep 4s
Type "curl -s 'http://127.0.0.1:4011/v1/events?type=OrderPlaced&where=data.orderId:o-77' | jq -c '{count, valid: .events[0].valid}'" Enter Sleep 4s
Type "clear" Enter
Type "mkdir -p project && evic init --agents -C project --force" Enter Sleep 4s
Type "evic mock --json 2>&1 | jq -c '{code, exit}'" Enter Sleep 4s
Type "clear" Enter
Type `curl -s -d '{"type":"OrderPlaced","data":{"total":"free"}}' http://127.0.0.1:4011/v1/mock | jq .event.valid` Enter Sleep 3s
Type `curl -s -d '{"type":"OrderShipped"}' http://127.0.0.1:4011/v1/mock` Enter Sleep 5s
