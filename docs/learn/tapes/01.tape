# Lesson 1: what evic is, and a first look. The terminal parts of the episode.
# Record it with `task tapes` (scripts/tapes), which runs evic demo on
# 127.0.0.1:4010, writes the files this lesson's marked blocks create into
# a scratch directory, starts the evic the lesson has in a second
# terminal, and runs vhs on every tape there; `task tapes:check`
# validates the syntax. Just this one:
#   go run ./scripts/tapes -only 01
Output docs/learn/tapes/01.gif
Set Shell "bash"
Set FontSize 16
Set Width 1200
Set Height 720
Set Theme "Catppuccin Mocha"
Set TypingSpeed 40ms

Type "evic version" Enter Sleep 2s
Type "clear" Enter
Type "curl -s http://127.0.0.1:4010/v1/health" Enter Sleep 3s
Type "clear" Enter
Type "curl -s 'http://127.0.0.1:4010/v1/events?type=PaymentSettled&where=data.paymentId:p-1000' | jq ." Enter Sleep 6s
Type "clear" Enter
Type "curl -s 'http://127.0.0.1:4010/v1/events?type=PaymentSettled&where=data.paymentId:p-1000' | jq .count" Enter Sleep 3s
Type "curl -s 'http://127.0.0.1:4010/v1/events?type=ReceiptEmailed&where=data.paymentId:p-1000' | jq -r '.events[0].data.to'" Enter Sleep 4s
