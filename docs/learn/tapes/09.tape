# Lesson 9: work with agents. The terminal parts of the episode.
# Record it with `task tapes` (scripts/tapes), which runs evic demo on
# 127.0.0.1:4010, writes the files this lesson's marked blocks create into
# a scratch directory, starts the evic the lesson has in a second
# terminal, and runs vhs on every tape there; `task tapes:check`
# validates the syntax. Just this one:
#   go run ./scripts/tapes -only 09
Output docs/learn/tapes/09.gif
Set Shell "bash"
Set FontSize 16
Set Width 1200
Set Height 720
Set Theme "Catppuccin Mocha"
Set TypingSpeed 40ms

Type "mkdir -p project && evic init --agents -C project --force" Enter Sleep 4s
Type "ls project/.claude/skills && jq -c .mcpServers.evic project/.mcp.json" Enter Sleep 4s
Type "clear" Enter
Type "evic mock --json 2>&1 | jq -c '{code, exit}'" Enter Sleep 4s
