# home-dashboard

One page that shows whether the home internet is up, any alerts that are firing, with up to 7 days of latency, failed checks, traffic and gateway load, the health of the Kubernetes cluster, open GitHub issues, and links to other home services. It says how old its data is, and stops saying "Online" when that data is out of date. One Go binary with no dependencies.

## Where the data comes from

| Data | Source |
|---|---|
| Up/down, latency, failed checks | The dashboard connects to three public servers every 10 seconds. This needs nothing from UniFi. |
| Traffic, gateway CPU and memory, clients, last speed test | The UDM's Network app, every 30 seconds, using an API key |
| Nodes, pods, node CPU and memory | The Kubernetes API, every 30 seconds, read-only. CPU and memory need metrics-server. |
| Firing alerts | Alertmanager's API, every 30 seconds. Silenced and inhibited alerts are left out, and so are Watchdog and InfoInhibitor, which fire on purpose. |
| Open issues | GitHub's API, every 5 minutes, using a token for private repos |
| Contribution graph | The public GitHub profile page, every 5 minutes. The API leaves out private work in repos the token can't see. If GitHub changes the page, the graph stops updating and says so. |
| Past traffic at startup | The UDM's own 5-minute and hourly history. **Doesn't work on UniFi Network 11.x**, see below. |

- **Alerts:** a bell at the left of the links bar shows how many are firing (red if any is critical, amber otherwise, `?` if Alertmanager stops answering). Clicking it opens the list.
- **Outage:** every server fails twice in a row while the gateway still answers. If the gateway doesn't answer either, the page says "Can't tell", because the fault is inside the network.
- **UniFi API:** Ubiquiti's documented API has no WAN latency, speed test or traffic history, so this uses the endpoints behind the UniFi web app (`stat/health` and `stat/report`). A UniFi update could change them. The internet checks would keep working.
- **History:** it's kept in memory, and saved every 15 minutes and on shutdown to `HISTORY_CONFIGMAP`, `DATA_DIR` or both. At startup, the ConfigMap wins if it has anything in it. If a saved copy can't be read, the dashboard keeps trying and saves nothing until it can, so it never replaces good history with an empty one.
- **Past traffic on Network 11.x:** the console answers `stat/report` with an empty list, so nothing is filled in (seen on the UDM Pro on 2026-12-26). According to [another client's source](https://github.com/Art-of-WiFi/UniFi-API-client), the replacement is `/v2/api/stats/recent/series`. The dashboard doesn't use it yet.

## Settings

| Variable | Default | |
|---|---|---|
| `LINKS` | none | One `Name=URL` per line, optionally followed by ` \| ` and a short note. A `[Group]` line starts a new menu. |
| `KUBE_URL` | none | A Kubernetes API that needs no login, such as `kubectl proxy`. Inside a cluster, leave it out: the pod's service account is used, and needs to `list` nodes, pods and `nodes.metrics.k8s.io`. |
| `ALERTMANAGER_URL` | none | An Alertmanager to show firing alerts from, such as `http://alertmanager:9093`. Without it there's no alerts section. |
| `ALERTS_LINK` | none | Where "See all alerts" goes, such as Grafana's alerting page |
| `UNIFI_API_KEY` | none | Without it, only the internet checks run |
| `UNIFI_URL`, `UNIFI_SITE` | `https://10.0.0.1`, `default` | |
| `UNIFI_CERT_SHA256` | none | Fingerprint of the UDM's certificate. Without it the certificate isn't checked. |
| `GITHUB_REPOS` | none | Repos to list open issues for, as `owner/name`, separated by spaces. Each gets its own section. "Next" lists issues labelled `next` or in a milestone with a due date; without any, it lists the newest. |
| `GITHUB_USER` | none | Whose contribution graph to show. To count private work, turn on private contributions in the GitHub profile settings. |
| `GITHUB_TOKEN` | none | Needed for private repos: a fine-grained token with only `Issues: read` on them |
| `PROBE_TARGETS` | `1.1.1.1:443 8.8.8.8:443 9.9.9.9:443` | Separated by spaces |
| `GATEWAY_ADDR` | `10.0.0.1:443` | |
| `HISTORY_CONFIGMAP` | none | `namespace/name` of a ConfigMap to keep history in. It must exist, and the service account needs `get` and `patch` on it. |
| `DATA_DIR` | none | A folder to keep history in |
| `LISTEN` | `:8080` | |

## Run it on the Mac

```bash
make run     # http://localhost:8080
make test
make lint
```

## Changelog

Add a line to [CHANGELOG.md](CHANGELOG.md) with every change. It follows the format of the one in written-notes:

- **One section per day,** newest first: `### Collected changes — December 29, 2026`.
- **Groups, in this order, leaving out empty ones:** Breaking changes, New features, Improvements, Bug fixes, Security, Infrastructure, Documentation.
- **One line per change,** saying what's different now, with the issue number at the end if there is one.
- **A tag for who it matters to:** `[user]` for anyone looking at the page, `[ops]` for running or setting it up, `[internal]` for changes behind the scenes.

## Deploy to theverse-lab

Commit, then run `make release`. It runs the tests and linter on this machine, and pushes to `main` only if they pass. GitHub then builds and publishes `ghcr.io/zachthieme/home-dashboard`, tagged with the commit's full SHA. It doesn't run the tests, so don't push to `main` directly. The Kubernetes manifest, the API key steps and the upgrade steps are in the home-lab repo, under `clusters/theverse-lab/apps/home-dashboard/`. Omni applies it from there.
