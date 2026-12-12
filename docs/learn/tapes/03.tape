# Lesson 3: ask precise questions. The terminal parts of the episode.
# Record it with `task tapes` (scripts/tapes), which runs evic demo on
# 127.0.0.1:4010, writes the files this lesson's marked blocks create into
# a scratch directory, starts the evic the lesson has in a second
# terminal, and runs vhs on every tape there; `task tapes:check`
# validates the syntax. Just this one:
#   go run ./scripts/tapes -only 03
Output docs/learn/tapes/03.gif
Set Shell "bash"
Set FontSize 16
Set Width 1200
Set Height 720
Set Theme "Catppuccin Mocha"
Set TypingSpeed 40ms

Type "curl -s 'http://127.0.0.1:4010/v1/events?type=PaymentRefunded' | jq -c '.events[0] | {id, data}'" Enter Sleep 4s
Type "curl -s 'http://127.0.0.1:4010/v1/events?where=data.paymentId:p-1001&where=data.currency:EUR' | jq -c '.events[] | {id, type}'" Enter Sleep 4s
Type "clear" Enter
Type "curl -s 'http://127.0.0.1:4010/v1/events?type=PaymentSettled&where=data.amount:12.50' | jq .count" Enter Sleep 3s
Type "curl -s 'http://127.0.0.1:4010/v1/events?where=data.paymentId:p-1001&where=data.amount:%2242.00%22' | jq -c '.events[] | {id, amount: .data.amount}'" Enter Sleep 4s
Type "clear" Enter
Type "curl -s 'http://127.0.0.1:4010/v1/events?wher=data.paymentId:p-1000'" Enter Sleep 4s
Type "curl -s 'http://127.0.0.1:4010/v1/events?where=paymentId:p-1000'" Enter Sleep 4s
Type "clear" Enter
Type "cursor=$(curl -s http://127.0.0.1:4010/v1/events | jq -r .cursor)" Enter Sleep 1s
Type 'curl -s "http://127.0.0.1:4010/v1/events?since=$cursor" | jq .count' Enter Sleep 3s
Sleep 3s
Type 'curl -s "http://127.0.0.1:4010/v1/events?since=$cursor" | jq .count' Enter Sleep 3s
Type "clear" Enter
Type `curl -s -X POST http://127.0.0.1:4010/v1/events/search -H 'Content-Type: application/json' -d '{"type":"PaymentRefunded","where":["data.reason:the customer asked","data.paymentId:p-1000"]}' | jq .count` Enter Sleep 4s
