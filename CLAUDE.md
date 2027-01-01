# home-dashboard: guide for agents

Read [README.md](README.md) first, for what the dashboard does. Then read [docs/contributing.md](docs/contributing.md), for how to work on it: the checks, the Go version, the changelog's format and how a release works. Its settings are in [docs/settings.md](docs/settings.md), and how it behaves is in [docs/how-it-works.md](docs/how-it-works.md).

## Keep to the brief

- **Every line of "Desired behavior" counts,** not just the acceptance criteria. Before you finish, check each one against the code.
- **"Stays the same" includes small things:** when something is read, what is stored, and the exact log messages. Before replacing code, list what it does in the unusual cases (a notification during a pause, shutdown during a read), and check the new code does the same.
- **Don't change behaviour and explain it in the changelog.** If the brief seems wrong, or a difference seems harmless, stop and ask.

*Why: #3 merged five loops into one and passed every test, but dropped an alerts read that the old code made. The changelog said so, and nobody had agreed to it. Fixing it became #4.*

## Tests

- **Test the code that uses a shared helper,** not only the helper.
- **Test timing with `testing/synctest`,** not real waiting. Run a new timing test many times, such as `go test -race -count=200 -run TestPollLoop .`, because one pass can be luck.

## Checks

- **Always:** `make test lint`.
- **After changing anything in `internal/web/static` or `tests/pages`:** also `make test-pages`.
- **After changing `go.mod` or the Go version:** also `make vuln`.
- **After changing the `Dockerfile`, `go.mod` or the Go version:** also `make image`.
- **If you can't run one,** say so in your final message. vetinari's containers have no Docker, and its checks are only lint, tests and page tests.

## Changelog

If vetinari started you, write `changelog.d/<issue>.md` ([how](changelog.d/README.md)), not `CHANGELOG.md`.

## Never release

Don't run `make release` or `make publish`, or push to `main`, unless the person asks for it in this session. Each one publishes a new image.

## Writing or checking an issue

- **Before `ready-for-agent`:** the brief needs a `Touches:` line for files it changes and `Creates:` for new ones. Don't list `CHANGELOG.md` or `changelog.d/<issue>.md`.
- **Before closing a `pending-verify` issue:** compare the merged code with the code before it, line by line of the brief. Passing tests aren't enough. A difference the brief didn't ask for keeps the issue open until the person decides.
