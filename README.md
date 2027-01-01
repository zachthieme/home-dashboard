# home-dashboard

One page that shows whether the home internet is up, any alerts that are firing, with up to 7 days of latency, failed checks, traffic and gateway load, the Kubernetes cluster drawn as it sits in its rack, with temperatures and apps, open GitHub issues, and links to other home services. It says how old its data is, and stops saying "Online" when that data is out of date. One Go binary with no dependencies.

It publishes what it measures at `/metrics` (Prometheus format) and keeps no history of its own: VictoriaMetrics collects the metrics, and the charts are drawn from what it keeps. Grafana and alert rules see the same numbers.

## Where the data comes from

| Data | Source |
|---|---|
| Up/down, latency, failed checks | The dashboard connects to three public servers every minute. This needs nothing from UniFi. |
| Traffic, gateway CPU and memory, clients, last speed test, each UniFi device's state and firmware | The UDM's Network app, every 5 minutes, using an API key |
| Which nodes are up, and how the apps are doing | The Kubernetes API, read-only, every 5 minutes, or every 30 seconds while something is down |
| Temperature, CPU, memory, disk and uptime of each machine; memory by app; failed jobs | VictoriaMetrics (`METRICS_URL`), every 5 minutes, from node-exporter, cAdvisor and kube-state-metrics. Without them, CPU and memory come from metrics-server and the rest is left out. |
| Which slot each machine is in | NetBox, every 5 minutes: the bays of the device named in `NETBOX_TRAY` |
| Firing alerts | Alertmanager's API, every 5 minutes (ntfy gets them straight from Alertmanager). Silenced and inhibited alerts are left out, and so are Watchdog and InfoInhibitor, which fire on purpose. |
| Open issues | GitHub's API, every 5 minutes, using a token for private repos |
| Contribution graph | The public GitHub profile page, every 5 minutes. The API leaves out private work in repos the token can't see. If GitHub changes the page, the graph stops updating and says so. |
| Charts | VictoriaMetrics (`METRICS_URL`), from the metrics this dashboard publishes. |

- **Alerts:** a bell at the left of the links bar shows how many are firing (red if any is critical, amber otherwise, `?` if Alertmanager stops answering). Clicking it opens the list.
- **Outage:** every server fails twice in a row (about 2 minutes) while the gateway still answers. If the gateway doesn't answer either, the page says "Can't tell", because the fault is inside the network.
- **The tray:** a machine is matched to its slot by name, so a node must have the same name in NetBox. One that NetBox doesn't have in the tray is listed beside it as "Not in the tray". If NetBox stops answering, the last layout stays; after a restart without NetBox, the nodes show without slots. A machine outside the cluster shows its temperature if VictoriaMetrics collects node-exporter from it.
- **Needs attention:** a strip that shows only when something is wrong: a node that stopped answering (and what ran on it), an app that isn't fully up, a pod that can't start, a job that failed in the last day, a machine at 80 °C or more, or a disk at least 85% full.
- **Memory by app** is approximate: "Operating system" is what's in use that no pod accounts for.
- **Setup tab:** shown when `NETINSTALL_URL` or `NETBOX_SYNC_URL` is set. This page has no login, so the installer itself checks a password before it starts anything; the dashboard passes it on and doesn't keep it. The dashboard refuses a Pi that is a cluster node, or any Pi while the cluster can't be read. "Update now" needs no password: it only does what the daily scan does. Requests from other sites' pages are refused.
- **Runbooks page:** the book icon, shown when `RUNBOOKS_REPO` or `RUNBOOKS_DIR` is set. With `RUNBOOKS_REPO`, it reads the Markdown files in that repo's `runbooks/` folder and its top-level `CHANGELOG.md` from GitHub every 5 minutes, with `GITHUB_TOKEN` (which then needs read-only **Contents** on it), downloading only files that changed and keeping the last copy if GitHub can't be read. Otherwise it draws the files in `RUNBOOKS_DIR`, re-read on every visit; with both, the folder is shown until GitHub has been read. A `README.md` among them is what the page opens on, before a runbook is picked, followed by the open issues of `GITHUB_REPOS`. A `CHANGELOG.md` among them is listed apart, next to the dashboard's own, which is built into the binary. It understands the Markdown the runbooks use (headings, lists, tables, code, links), not all of it, and never runs HTML in a file. Anyone who can open the dashboard can read them.
- **UniFi API:** Ubiquiti's documented API has no WAN latency, speed test or traffic history, so this uses the endpoints behind the UniFi web app (`stat/health` and `stat/device`). A UniFi update could change them. The internet checks would keep working.
- **History:** VictoriaMetrics keeps it (30 days in theverse-lab; the page shows up to 7). A restart loses nothing. If it can't be reached, the charts are empty and the page says so; the live status keeps working. After a restart, "Online since" is read back from the metrics.
- **Metrics:** `home_probe_*` and `home_internet_up` for the checks; `unifi_up`, `unifi_wan_*_bits_per_second`, `unifi_gateway_*_percent`, `unifi_clients`, `unifi_speedtest_*`, and per device `unifi_device_connected`, `unifi_device_uptime_seconds` and `unifi_device_info` (firmware). UniFi values disappear while UniFi can't be read, and `unifi_up` goes to 0.

## Settings

| Variable | Default | |
|---|---|---|
| `LINKS` | none | One `Name=URL` per line, optionally followed by ` \| ` and a short note. A `[Group]` line starts a new menu. |
| `KUBE_URL` | none | A Kubernetes API that needs no login, such as `kubectl proxy`. Inside a cluster, leave it out: the pod's service account is used, and needs to `list` nodes, pods and `nodes.metrics.k8s.io`. |
| `APPS` | none | Apps to show the state of, one `Name=namespace` or `Name=namespace/pod-prefix` per line, optionally followed by ` \| ` and a note. The link and note come from the entry in `LINKS` with the same name. |
| `NETBOX_URL`, `NETBOX_TOKEN` | none | Where to read the tray's layout, such as `http://netbox.netbox.svc`, and a token that can view device bays and devices |
| `NETBOX_HOST` | none | The host name to ask NetBox for, if it doesn't accept the one in `NETBOX_URL` |
| `NETBOX_TRAY` | `Pi tray` | The NetBox device whose bays hold the machines. Each bay's name must end with its number. |
| `NETINSTALL_URL` | none | The network installer's address, for the Setup tab. The Pis it offers come from NetBox: those with a MAC address on `eth0`, so the token has to be able to view interfaces too. |
| `NETBOX_SYNC_URL` | none | The address of `netbox-sync serve`, for the Setup tab's "Update now" button |
| `RUNBOOKS_REPO` | none | `owner/name` whose runbooks and `CHANGELOG.md` the Runbooks page reads from GitHub |
| `RUNBOOKS_PATH` | `runbooks` | The folder in `RUNBOOKS_REPO` that holds the runbooks |
| `RUNBOOKS_DIR` | none | A folder of Markdown files for the Runbooks page, used when `RUNBOOKS_REPO` isn't set or hasn't been read yet |
| `RUNBOOKS_URL` | none | That folder's web address, ending in `/`, such as `https://github.com/you/repo/blob/main/runbooks/`: where "Edit on GitHub" and links to other files go |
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
make vuln    # known vulnerabilities the code can reach
```

`go.mod` asks for Go 1.26.12 or newer; an older Go downloads it by itself. `make vuln` runs a pinned `govulncheck` with `go run`, so there's nothing to install.

## Changelog

Add a line to [CHANGELOG.md](CHANGELOG.md) with every change. Vetinari agents write theirs to [`changelog.d/`](changelog.d/README.md) instead, and vetinari moves them in when it merges the work. It follows the format of the one in written-notes:

- **One section per day,** newest first: `### Collected changes — December 29, 2026`.
- **Groups, in this order, leaving out empty ones:** Breaking changes, New features, Improvements, Bug fixes, Security, Infrastructure, Documentation.
- **One line per change,** saying what's different now, with the issue number at the end if there is one.
- **A tag for who it matters to:** `[user]` for anyone looking at the page, `[ops]` for running or setting it up, `[internal]` for changes behind the scenes.

## Deploy to theverse-lab

Commit, then run `make release`. It runs the tests, the linter and `govulncheck` on this machine, and pushes to `main` only if they pass. It doesn't push if `govulncheck` finds a vulnerability the code can reach, or can't run. GitHub then builds and publishes `ghcr.io/zachthieme/home-dashboard`, tagged with the commit's full SHA. Its builder, `golang:1.26-alpine`, doesn't download Go, so the build fails if that image is older than `go.mod` asks for. GitHub doesn't run the tests, so don't push to `main` directly. The Kubernetes manifest, the API key steps and the upgrade steps are in the home-lab repo, under `clusters/theverse-lab/apps/home-dashboard/`. Omni applies it from there.

## Licence

[MIT](LICENSE). The font, Schibsted Grotesk, has [its own licence](internal/web/static/fonts/LICENSE.txt) (SIL Open Font License).
