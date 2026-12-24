# Lesson 10: run it in a pipeline. The terminal parts of the episode.
# Record it with `task tapes` (scripts/tapes), which runs evic demo on
# 127.0.0.1:4010, writes the files this lesson's marked blocks create into
# a scratch directory, starts the evic the lesson has in a second
# terminal, and runs vhs on every tape there; `task tapes:check`
# validates the syntax. Just this one:
#   go run ./scripts/tapes -only 10
Output docs/learn/tapes/10.gif
Set Shell "bash"
Set FontSize 16
Set Width 1200
Set Height 720
Set Theme "Catppuccin Mocha"
Set TypingSpeed 40ms

Type "evic check --contracts ./asyncapi" Enter Sleep 3s
Type "cat shop-tests/orders.http" Enter Sleep 4s
Type "evic check --contracts ./asyncapi -C shop-tests" Enter Sleep 5s
Type `evic check --contracts ./asyncapi -C shop-tests --strict --format github || echo "exit $?"` Enter Sleep 6s
Type "clear" Enter
Type "sed -i.bak 's/OrderPlcaed/OrderPlaced/' shop-tests/orders.http" Enter Sleep 1s
Type "evic check --contracts ./asyncapi -C shop-tests --strict --format github" Enter Sleep 4s
Type "clear" Enter
Type "cat step.sh" Enter Sleep 6s
Type "sh -e step.sh" Enter Sleep 6s
Type `curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:4011/v1/health || true` Enter Sleep 3s
