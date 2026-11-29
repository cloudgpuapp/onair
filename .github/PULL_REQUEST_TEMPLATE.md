### What changed

### How you verified it

The command you ran and what it printed. `go test -race ./...` is the
baseline; for a change to what the tool reports, say which view or command
shows it.

### Invariants and fixtures

Read-only, no new network connection, unreadable sources still shown as
`unknown`, external commands only by absolute path through the runner. If this
adds or edits a fixture, confirm it was written by hand with invented names
and contains nothing from a real machine.

### Written with an agent?

Fine either way — just say so.
