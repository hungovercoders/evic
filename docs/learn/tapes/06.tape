# Lesson 6: listen on a real bus. The terminal parts of the episode.
# Record it with `task tapes` (scripts/tapes), which runs evic demo on
# 127.0.0.1:4010, writes the files this lesson's marked blocks create into
# a scratch directory, starts the evic the lesson has in a second
# terminal, and runs vhs on every tape there; `task tapes:check`
# validates the syntax. Just this one:
#   go run ./scripts/tapes -only 06
# The NATS walkthrough needs a broker, so it is not on the tape: the
# episode shows it on cards.
Output docs/learn/tapes/06.gif
Set Shell "bash"
Set FontSize 16
Set Width 1200
Set Height 720
Set Theme "Catppuccin Mocha"
Set TypingSpeed 40ms

Type "evic serve --help | grep -E -- '--(bus|sns|kafka|nats|rabbitmq) '" Enter Sleep 5s
Type "clear" Enter
Type "evic serve --kafka localhost:9092 --nats nats://localhost:4222 --topic orders" Enter Sleep 4s
Type "evic serve --kafka localhost:9092 --json 2>&1 | jq -r .code" Enter Sleep 3s
Type "clear" Enter
Type 'evic serve --nats "$NATS_URL"; echo exit $?' Enter Sleep 5s
