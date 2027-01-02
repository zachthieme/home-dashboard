# Contributing

How to build and check the dashboard, write the changelog, and release it. Agents also follow [CLAUDE.md](../CLAUDE.md).

## Build and check

```bash
make run     # http://localhost:8080
make build   # the binary, ./home-dashboard
make test
make test-pages # the pages in a real browser, with made-up data
make lint
make vuln    # known vulnerabilities the code can reach
make image   # the Docker image, as home-dashboard:dev
make publish # build and publish the image without GitHub Actions: see Release
```

`make vuln` runs a pinned `govulncheck` with `go run`, so there's nothing to install.

`make test-pages` needs Node and Chromium. It installs its packages by itself, and uses `/usr/bin/chromium`, or the browser from `npx playwright install chromium`, or the one `CHROMIUM` names. Its tests are in `tests/pages`. They answer every request themselves, so they contact nothing, and their data is invented: this repo is public, so don't copy names or runbooks from the lab.

## Go version

`go.mod` asks for Go 1.26.12 or newer. An older Go downloads it by itself.

The image's builder, `golang:1.26-alpine`, doesn't download Go, so the build fails if that image is older than `go.mod` asks for.

## Changelog

Add a line to [CHANGELOG.md](../CHANGELOG.md) with every change. Vetinari agents write theirs to [`changelog.d/`](../changelog.d/README.md) instead, and vetinari moves them in when it merges the work. It follows the format of the one in written-notes:

- **One section per day,** newest first: `### Collected changes — December 29, 2026`.
- **Groups, in this order, leaving out empty ones:** Breaking changes, New features, Improvements, Bug fixes, Security, Infrastructure, Architecture, Testing (changes only to tests or how they're run), Code quality, Documentation.
- **One line per change,** saying what's different now, with the issue number at the end if there is one.
- **A tag for who it matters to:** `[user]` for anyone looking at the page, `[ops]` for running or setting it up, `[internal]` for changes behind the scenes.

## Release

Commit, then run `make release`. It runs the tests, the page tests, the linter and `govulncheck` on this machine, and pushes to `main` only if they pass. It doesn't push if `govulncheck` finds a vulnerability the code can reach, or can't run.

GitHub then builds and publishes `ghcr.io/zachthieme/home-dashboard`, tagged with the commit's full SHA. GitHub doesn't run the tests, so don't push to `main` directly.

If GitHub Actions is down or broken, run `make publish` after the push. It builds the same image, with the same tags, on this machine (Mac or Linux) and publishes it, from the newest commit on GitHub's `main`. It does nothing if that commit's image is already there. It needs Docker running, and `gh` allowed to publish packages: `gh auth refresh -s write:packages`, once per machine.

Deploying it to theverse-lab, creating its secrets and upgrading it are documented in the home-lab repo, under `clusters/theverse-lab/apps/home-dashboard/`, which Omni applies.
