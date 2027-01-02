# How it works

Why the page shows what it does: where each part gets its data, how it behaves, and what happens when a source can't be read. How to turn each part on is in [the settings](settings.md).

## No login

The page, its Setup tab and its Runbooks page have no login. Anyone who can open the dashboard can see everything on it and read the runbooks. How the Setup tab guards an install is in [Who can start an install](#who-can-start-an-install).

## Where the data comes from

| Data | Source |
|---|---|
| Up/down, latency, failed checks | The dashboard connects to three public servers every minute. |
| Traffic, gateway CPU and memory, clients, last speed test, each UniFi device's state and firmware | The UDM's Network app, every 5 minutes, using an API key. See [the UniFi API](#the-unifi-api). |
| Which nodes are up, and how the apps are doing | The Kubernetes API, read-only, every 5 minutes, or every 30 seconds while something is down |
| Temperature, CPU, memory, disk and uptime of each machine; memory by app; failed jobs | VictoriaMetrics ([`METRICS_URL`](settings.md#charts)), every 5 minutes, from node-exporter, cAdvisor and kube-state-metrics. Without them, CPU and memory come from metrics-server and the rest is left out. |
| Which slot each machine is in | NetBox, every 5 minutes: the bays of the device named in [`NETBOX_TRAY`](settings.md#netbox-and-the-tray) |
| Firing alerts | Alertmanager's API, every 5 minutes. ntfy gets them straight from Alertmanager. |
| Open issues | GitHub's API, every 5 minutes, using a token for private repos |
| Contribution graph | The public GitHub profile page, every 5 minutes. The API leaves out private work in repos the token can't see. |
| Runbooks | GitHub's API, or a folder. See [the Runbooks page](#runbooks-page). |
| Updates | VictoriaMetrics ([`METRICS_URL`](settings.md#charts)), every 5 minutes, and the latest release on GitHub of each repo in [`UPDATES_RELEASES`](settings.md#updates), every hour. See [Updates](#updates). |
| Charts | VictoriaMetrics ([`METRICS_URL`](settings.md#charts)), from [the metrics this dashboard publishes](#metrics) |

## Outage

The page shows an outage when every server fails twice in a row (about 2 minutes) while the gateway still answers. If the gateway doesn't answer either, the page says "Can't tell", because the fault is inside the network.

## Alerts

A bell at the left of the links bar shows how many alerts are firing: red if any is critical, amber otherwise. Clicking it opens the list.

Silenced and inhibited alerts are left out, and so are Watchdog and InfoInhibitor, which fire on purpose.

With an ntfy topic set, the bell also lists the topic's newest notifications from the last 12 hours, up to 50: Alertmanager's, and anything else sent there, like UniFi alarms. A new notification refreshes the firing list at once.

## Updates

With [`UPDATES`](settings.md#updates) on, an icon beside the bell shows how many apps have a newer version. Clicking it opens the list: each app, sorted by name, with what's running and what's newer, such as "13.3.2 → 13.4.1", and the apps that couldn't be checked. It doesn't install anything or notify anyone. The number isn't red or amber: an update isn't a fault.

The icon is there only when something is newer, or when something can't be checked. Then, with nothing newer, it shows `?`. It isn't there until the metrics and every repo have been tried once.

### The metrics it reads

Something else has to put these in VictoriaMetrics. Each series' value is 1 unless it says otherwise, and versions have no leading `v`.

| Metric | Meaning |
|---|---|
| `updates_ready{app,current,latest}` | This app has a newer version. |
| `updates_check_ok` | 1 when `updates_ready` can be trusted, 0 when whatever fills it is broken. It's needed whenever updates are on, even with no `updates_ready`: without it, the check is taken to be broken. |
| `updates_running{app,version}` | This version of this app is running. The dashboard looks up its newest release itself: GitHub's latest release of the app's repo in [`UPDATES_RELEASES`](settings.md#updates), without a leading `v`. GitHub leaves pre-releases out. |

- Versions are compared as numbers, part by part, so 1.10.0 is newer than 1.9.0, and missing parts count as 0, so 1.10 is the same as 1.10.0.
- **`updates_ready` comes first.** Its rows are used as they were when `updates_check_ok` was last 1, however old they are. If it hasn't been 1 since the dashboard started, none are used. An app with rows in use is shown from them, with the lowest `current` and the highest `latest`. Its `updates_running` and its release aren't used.
- **Any other app is checked against its release, if it's in `UPDATES_RELEASES`,** and is left out if it isn't. It's an update only when the release is newer than what's running. Of several running versions, such as during an upgrade, the lowest counts.
- **An app couldn't be checked** when a version in its `updates_ready` rows in use has a part that isn't a number. Any other app in `UPDATES_RELEASES` couldn't be checked when it has no `updates_running`, when a running version has such a part, or when its release has never been read.

## Open issues

Each repo gets its own section. "Next" lists issues labelled `next` or in a milestone with a due date. Without any, it lists the newest.

## The tray

The cluster is drawn as the tray it sits in. A machine is matched to its slot by name, so a node must have the same name in NetBox.

A node that NetBox doesn't have in the tray is listed beside it as "Not in the tray".

A machine outside the cluster shows its temperature if VictoriaMetrics collects node-exporter from it.

## Needs attention

A strip that shows only when something is wrong:

- a node that stopped answering, and what ran on it
- an app that isn't fully up
- a pod that can't start
- a job that failed in the last day
- a machine at 80 °C or more
- a disk at least 85% full

## Memory by app

This is approximate: "Operating system" is what's in use that no pod accounts for.

## Setup tab

The Setup tab installs Talos on a Pi over the network, or checks its drives first, and shows the progress. It also has an "Update now" button that scans the network into NetBox.

The Pis it offers come from NetBox: those with a MAC address on `eth0`.

### Who can start an install

The page has [no login](#no-login), so the installer itself checks a password before it starts anything. The dashboard passes the password on and doesn't keep it.

"Update now" needs no password: it only does what the daily scan does.

### What it refuses

- A Pi that is a cluster node.
- Any Pi while the cluster can't be read.
- Requests from other sites' pages.

## Runbooks page

The Runbooks page is behind the book icon.

### Where the files come from

The runbooks come from a GitHub repo or from a folder. [The settings](settings.md#runbooks) say which is used when.

- **From GitHub,** it reads the Markdown files in the repo's runbooks folder, and the repo's top-level `CHANGELOG.md` if it has one, every 5 minutes. It downloads only the runbooks that changed, but the `CHANGELOG.md` every time.
- **From a folder,** it reads the files again on every visit.

### What the page shows

- A `README.md` among the files is what the page opens on, before a runbook is picked. Below it are the open issues of the repos in [`GITHUB_REPOS`](settings.md#github).
- A `CHANGELOG.md` among the files is listed apart, next to the dashboard's own changelog, which is built into the binary.
- "Edit on GitHub" on the lab's changelog, and the relative links in it, go from that changelog's own folder. For the repo's top-level `CHANGELOG.md`, that's [`RUNBOOKS_URL`](settings.md#runbooks) with as many folders taken off the end as `RUNBOOKS_PATH` has, such as two for `docs/runbooks`. For one among the runbooks, it's the runbooks' folder. Each read from GitHub works it out again, so the links follow the text when the top-level one appears or goes. Links to a runbook by its file name, and to headings, stay in the page.
- The dashboard's own changelog has no "Edit on GitHub". Without `RUNBOOKS_URL` nothing has one, and relative links show as text.

### What Markdown it understands

It understands the Markdown the runbooks use (headings, lists, tables, code, links), not all of it. It never runs HTML in a file.

## History and charts

VictoriaMetrics keeps the history: 30 days in theverse-lab, of which the page shows up to 7. A restart loses nothing.

## When a source fails

The page says how old its data is, and stops saying "Online" when that data is out of date.

| Source | When it can't be read |
|---|---|
| UniFi | Its values disappear from `/metrics`, and `unifi_up` goes to 0. The page keeps the last traffic and gateway numbers, and says when they're from. If UniFi hasn't been read since the dashboard started, those numbers are missing, and the page doesn't say why. The internet checks keep working. |
| VictoriaMetrics | The charts are empty and the page says so. The machines' temperatures and the other numbers that come only from it are missing too, and the page says the temperatures can't be read. The live status keeps working. |
| Kubernetes API | The last numbers stay, marked as old, with the time they're from. [Needs attention](#needs-attention) is hidden. If the cluster has never been read, the page says it isn't answering. |
| NetBox | The last layout of the tray stays. After a restart without NetBox, the nodes show without slots. |
| Alertmanager | If alerts were firing at the last read, the bell keeps their count, and its list says when it's from. Otherwise the bell shows `?`. |
| ntfy | The bell's list says the feed isn't connected, so recent notifications may be missing. The dashboard keeps trying to reconnect, and firing alerts are still read from Alertmanager every 5 minutes. |
| GitHub, for open issues | Each repo's last list stays, with the time it's from. If GitHub refused, the main page says to check the token. |
| GitHub's profile page, for the contribution graph | If GitHub changes the page, the contribution graph stops updating and says so. |
| GitHub, for runbooks | The last copy read stays. |
| VictoriaMetrics, for updates | If any of the three queries fails, the last metrics read stay, and the updates list says the metrics can't be read, and when they last were. If they've never been read, that's all it says. Releases are still read. |
| `updates_check_ok` 0 or missing | The rows from `updates_ready` stay as they were when it was last 1, and the updates list says the check isn't working, and when it last was. If it hasn't been 1 since the dashboard started, those rows aren't used, and the list gives no time. Apps without rows in use are still checked against their releases. It's logged as a failed read. |
| GitHub, for an app's latest release | That app's last known release stays, and its repo is read again after 5 minutes, until a read works. If it has never been read, an app that [needs it](#the-metrics-it-reads) couldn't be checked. A release whose tag isn't numbers, such as `1.14.0-beta.0`, counts as GitHub not being readable. |

After the metrics or the check fail, or when an app couldn't be checked, the updates icon shows `?` if nothing is newer. When the dashboard's own server stops answering, the icon stays as it was, and its list says so.

## Known limits

### The UniFi API

Ubiquiti's documented API has no WAN latency, speed test or traffic history, so this uses the endpoints behind the UniFi web app (`stat/health` and `stat/device`). They are undocumented, and a UniFi update could change them: see [when a source fails](#when-a-source-fails).

### Elsewhere on this page and in the settings

- [No login](#no-login) on the page, the Setup tab or the Runbooks page.
- [Memory by app](#memory-by-app) is approximate.
- [The tray](#the-tray) matches machines by name.
- The contribution graph is read from [GitHub's profile page](#when-a-source-fails), not an API.
- The Runbooks page understands [only some Markdown](#what-markdown-it-understands).
- Without a fingerprint, [the UDM's certificate isn't checked](settings.md#unifi).
- [The ntfy topic name is a secret](settings.md#alerts).

## Metrics

The dashboard publishes these at `/metrics`, in Prometheus format:

- `home_probe_*` and `home_internet_up` for the checks.
- `unifi_up`, `unifi_wan_*_bits_per_second`, `unifi_gateway_*_percent`, `unifi_clients` and `unifi_speedtest_*`.
- Per UniFi device: `unifi_device_connected`, `unifi_device_uptime_seconds` and `unifi_device_info` (firmware).
