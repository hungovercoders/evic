# Lesson 7: assert on events from apic. The terminal parts of the episode.
# Record it with `task tapes` (scripts/tapes), which runs evic demo on
# 127.0.0.1:4010, writes the files this lesson's marked blocks create into
# a scratch directory, starts the evic the lesson has in a second
# terminal, and runs vhs on every tape there; `task tapes:check`
# validates the syntax. Just this one:
#   go run ./scripts/tapes -only 07
# apic list is wider than the usual window, so this tape is too. It
# needs apic on PATH, or APIC set to its path.
Output docs/learn/tapes/07.gif
Set Shell "bash"
Set FontSize 16
Set Width 2100
Set Height 800
Set Theme "Catppuccin Mocha"
Set TypingSpeed 40ms

Type "mkdir -p shop && evic init --apic -C shop --force" Enter Sleep 3s
Type "apic list -C shop" Enter Sleep 5s
Type "clear" Enter
Type "apic run event-published -C shop --var type=PaymentSettled --var field=paymentId --var value=p-1000 | tail -3" Enter Sleep 5s
Type "clear" Enter
Type "cat shop/features/payments.feature" Enter Sleep 4s
Type "apic test -C shop" Enter Sleep 8s
