# home-dashboard

One page that shows whether the home internet is up, any alerts that are firing, with up to 7 days of latency, failed checks, traffic and gateway load, the health of the Kubernetes cluster, open GitHub issues, and links to other home services. It says how old its data is, and stops saying "Online" when that data is out of date. One Go binary with no dependencies.

It publishes what it measures at `/metrics` (Prometheus format) and keeps no history of its own: VictoriaMetrics collects the metrics, and the charts are drawn from what it keeps. Grafana and alert rules see the same numbers.

## Where the data comes from

| Data | Source |
|---|---|
| Up/down, latency, failed checks | The dashboard connects to three public servers every minute. This needs nothing from UniFi. |
| Traffic, gateway CPU and memory, clients, last speed test, each UniFi device's state and firmware | The UDM's Network app, every 5 minutes, using an API key |
| Nodes, pods, node CPU and memory | The Kubernetes API, every 5 minutes, read-only. CPU and memory need metrics-server. |
| Firing alerts | Alertmanager's API, every 5 minutes (ntfy gets them straight from Alertmanager). Silenced and inhibited alerts are left out, and so are Watchdog and InfoInhibitor, which fire on purpose. |
| Open issues | GitHub's API, every 5 minutes, using a token for private repos |
| Contribution graph | The public GitHub profile page, every 5 minutes. The API leaves out private work in repos the token can't see. If GitHub changes the page, the graph stops updating and says so. |
| Charts | VictoriaMetrics (`METRICS_URL`), from the metrics this dashboard publishes. |

- **Alerts:** a bell at the left of the links bar shows how many are firing (red if any is critical, amber otherwise, `?` if Alertmanager stops answering). Clicking it opens the list.
- **Outage:** every server fails twice in a row (about 2 minutes) while the gateway still answers. If the gateway doesn't answer either, the page says "Can't tell", because the fault is inside the network.
- **UniFi API:** Ubiquiti's documented API has no WAN latency, speed test or traffic history, so this uses the endpoints behind the UniFi web app (`stat/health` and `stat/device`). A UniFi update could change them. The internet checks would keep working.
- **History:** VictoriaMetrics keeps it (30 days in theverse-lab; the page shows up to 7). A restart loses nothing. If it can't be reached, the charts are empty and the page says so; the live status keeps working. After a restart, "Online since" is read back from the metrics.
- **Metrics:** `home_probe_*` and `home_internet_up` for the checks; `unifi_up`, `unifi_wan_*_bits_per_second`, `unifi_gateway_*_percent`, `unifi_clients`, `unifi_speedtest_*`, and per device `unifi_device_connected`, `unifi_device_uptime_seconds` and `unifi_device_info` (firmware). UniFi values disappear while UniFi can't be read, and `unifi_up` goes to 0.

## Settings

| Variable | Default | |
|---|---|---|
| `LINKS` | none | One `Name=URL` per line, optionally followed by ` \| ` and a short note. A `[Group]` line starts a new menu. |
| `KUBE_URL` | none | A Kubernetes API that needs no login, such as `kubectl proxy`. Inside a cluster, leave it out: the pod's service account is used, and needs to `list` nodes, pods and `nodes.metrics.k8s.io`. |
| `ALERTMANAGER_URL` | none | An Alertmanager to show firing alerts from, such as `http://alertmanager:9093`. Without it there's no alerts section. |
| `ALERTS_LINK` | none | Where "See all alerts" goes, such as Grafana's alerting page |
| `NTFY_TOPIC_URL` | none | An ntfy topic to follow, such as `https://ntfy.sh/<topic>`: the bell lists its last 12 hours of notifications (Alertmanager's and anything else sent there, like UniFi alarms), and a new one refreshes the firing list at once. Needs `ALERTMANAGER_URL`. The topic name is a secret: set it from a Kubernetes Secret. |
| `UNIFI_API_KEY` | none | Without it, only the internet checks run |
| `UNIFI_URL`, `UNIFI_SITE` | `https://10.0.0.1`, `default` | |
| `UNIFI_CERT_SHA256` | none | Fingerprint of the UDM's certificate. Without it the certificate isn't checked. |
| `GITHUB_REPOS` | none | Repos to list open issues for, as `owner/name`, separated by spaces. Each gets its own section. "Next" lists issues labelled `next` or in a milestone with a due date; without any, it lists the newest. |
| `GITHUB_USER` | none | Whose contribution graph to show. To count private work, turn on private contributions in the GitHub profile settings. |
| `GITHUB_TOKEN` | none | Needed for private repos: a fine-grained token with only `Issues: read` on them |
| `PROBE_TARGETS` | `1.1.1.1:443 8.8.8.8:443 9.9.9.9:443` | Separated by spaces |
| `GATEWAY_ADDR` | `10.0.0.1:443` | |
| `METRICS_URL` | none | Where the charts' history is read from: VictoriaMetrics or another server with the Prometheus query API, such as `http://vmsingle:8428`. Without it there are no charts. |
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
