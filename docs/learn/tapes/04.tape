# Lesson 4: prove something did not happen. The terminal parts of the episode.
# Record it with `task tapes` (scripts/tapes), which runs evic demo on
# 127.0.0.1:4010, writes the files this lesson's marked blocks create into
# a scratch directory, starts the evic the lesson has in a second
# terminal, and runs vhs on every tape there; `task tapes:check`
# validates the syntax. Just this one:
#   go run ./scripts/tapes -only 04
Output docs/learn/tapes/04.gif
Set Shell "bash"
Set FontSize 16
Set Width 1200
Set Height 720
Set Theme "Catppuccin Mocha"
Set TypingSpeed 40ms

Type "curl -s 'http://127.0.0.1:4010/v1/events?type=PaymentFailed&absent=2s' | jq -c ." Enter Sleep 5s
Type "curl -s 'http://127.0.0.1:4010/v1/events?type=PaymentSettled&absent=2s' | jq -c '{count: (.count > 0), held: .absent.held}'" Enter Sleep 4s
Type "clear" Enter
Type "cursor=$(curl -s http://127.0.0.1:4010/v1/events | jq -r .cursor)" Enter Sleep 1s
Type 'curl -s "http://127.0.0.1:4010/v1/events?type=PaymentRefunded&where=data.paymentId:p-1000&since=$cursor&absent=2s" | jq -c .absent' Enter Sleep 5s
Type "clear" Enter
Type "curl -s 'http://127.0.0.1:4010/v1/events?type=PaymentFailed&absent=1h' | jq -r .error.code" Enter Sleep 3s
Type "curl -s 'http://127.0.0.1:4010/v1/events?type=PaymentRefunded&where=data.paymentId:p-1000&absent=1s' | jq -c .absent" Enter Sleep 4s
