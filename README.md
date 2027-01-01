# home-dashboard

One page that shows whether the home internet is up, any alerts that are firing, with up to 7 days of latency, failed checks, traffic and gateway load, the Kubernetes cluster drawn as it sits in its rack, with temperatures and apps, open GitHub issues, and links to other home services. It says how old its data is, and stops saying "Online" when that data is out of date. One Go binary with no dependencies.

It publishes what it measures at `/metrics` (Prometheus format) and keeps no history of its own: VictoriaMetrics collects the metrics, and the charts are drawn from what it keeps. Grafana and alert rules see the same numbers.

## Run it

You need Go ([which version](docs/contributing.md#go-version)).

```bash
make run     # http://localhost:8080
```

With no settings, it shows the internet checks. Each setting turns on another part, such as UniFi, the cluster or alerts. They are all environment variables, listed in [the settings](docs/settings.md).

The page has no login, so run it where only people you trust can reach it. [No login](docs/how-it-works.md#no-login) says what that means.

## Where everything else is

| To find out | Read |
|---|---|
| What each setting does, its default, and the access a token needs | [docs/settings.md](docs/settings.md) |
| Where the data comes from, how each part of the page behaves, what happens when a source fails, known limits, and the metrics it publishes | [docs/how-it-works.md](docs/how-it-works.md) |
| How to build, test and release it, and how to write the changelog | [docs/contributing.md](docs/contributing.md) |
| What changed, and when | [CHANGELOG.md](CHANGELOG.md) |

## Licence

[MIT](LICENSE). The font, Schibsted Grotesk, has [its own licence](internal/web/static/fonts/LICENSE.txt) (SIL Open Font License).
