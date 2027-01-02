# Settings

Every setting is an environment variable. Leave one out, or set it to nothing, and its default is used. Most parts of the page whose setting isn't there are left out. The charts aren't: without `METRICS_URL` the History section stays, with empty charts, and without `UNIFI_API_KEY` the traffic and gateway load charts stay, empty.

What each part shows, and what happens when its source fails, is in [how it works](how-it-works.md).

## Links and apps

| Variable | Default | What it does |
|---|---|---|
| `LINKS` | none | One `Name=URL` per line, optionally followed by ` \| ` and a short note. A `[Group]` line starts a new menu. |
| `APPS` | none | Apps to show the state of, one `Name=namespace` or `Name=namespace/pod-prefix` per line, optionally followed by ` \| ` and a note. The link and note come from the entry in `LINKS` with the same name. |

## Internet checks

| Variable | Default | What it does |
|---|---|---|
| `PROBE_TARGETS` | `1.1.1.1:443 8.8.8.8:443 9.9.9.9:443` | The public servers to connect to, separated by spaces |
| `GATEWAY_ADDR` | `10.0.0.1:443` | The gateway, tried only when none of the public servers answers, to tell [an outage](how-it-works.md#outage) from a fault inside the network |

## UniFi

| Variable | Default | What it does |
|---|---|---|
| `UNIFI_API_KEY` | none | An API key for the UDM's Network app. Without it, UniFi isn't read, and the page shows the internet checks without traffic or gateway load. |
| `UNIFI_URL` | `https://10.0.0.1` | The UDM's address |
| `UNIFI_SITE` | `default` | The UniFi site to read |
| `UNIFI_CERT_SHA256` | none | Fingerprint of the UDM's certificate. Without it the certificate isn't checked. |

## Kubernetes

| Variable | Default | What it does |
|---|---|---|
| `KUBE_URL` | none | A Kubernetes API that needs no login, such as `kubectl proxy`. Inside a cluster, leave it out: the pod's service account is used, and needs to `list` nodes, pods and `nodes.metrics.k8s.io`. |

## Charts

| Variable | Default | What it does |
|---|---|---|
| `METRICS_URL` | none | Where the charts' history is read from: VictoriaMetrics or another server with the Prometheus query API, such as `http://vmsingle:8428`. Without it the History section stays, with empty charts. The machines' temperatures, and [the other numbers that come only from VictoriaMetrics](how-it-works.md#where-the-data-comes-from), need it too. With [`UPDATES`](#updates) on, it's also where `updates_ready`, `updates_check_ok` and `updates_running` are read from. |

## NetBox and the tray

The tray needs the cluster too: `KUBE_URL`, or running inside it.

| Variable | Default | What it does |
|---|---|---|
| `NETBOX_URL` | none | Where to read the tray's layout, such as `http://netbox.netbox.svc` |
| `NETBOX_TOKEN` | none | A NetBox token that can view device bays and devices. For the Setup tab, it has to be able to view interfaces too. |
| `NETBOX_HOST` | none | The host name to ask NetBox for, if it doesn't accept the one in `NETBOX_URL` |
| `NETBOX_TRAY` | `Pi tray` | The NetBox device whose bays hold the machines. Each bay's name must end with its number. |

## Setup tab

Either of these turns on [the Setup tab](how-it-works.md#setup-tab). The Pis it offers come from NetBox, so installing needs [NetBox](#netbox-and-the-tray) set too.

| Variable | Default | What it does |
|---|---|---|
| `NETINSTALL_URL` | none | The network installer's address |
| `NETBOX_SYNC_URL` | none | The address of `netbox-sync serve`, for the Setup tab's "Update now" button |

## Runbooks

Either `RUNBOOKS_REPO` or `RUNBOOKS_DIR` turns on [the Runbooks page](how-it-works.md#runbooks-page).

| Variable | Default | What it does |
|---|---|---|
| `RUNBOOKS_REPO` | none | `owner/name` whose runbooks the Runbooks page reads from GitHub. The token it needs is under [GitHub](#github). |
| `RUNBOOKS_PATH` | `runbooks` | The folder in `RUNBOOKS_REPO` that holds the runbooks |
| `RUNBOOKS_DIR` | none | A folder of Markdown files for the Runbooks page, used when `RUNBOOKS_REPO` isn't set or hasn't been read yet |
| `RUNBOOKS_URL` | none | The runbooks folder's web address, ending in `/`, such as `https://github.com/you/repo/blob/main/runbooks/`: where "Edit on GitHub" and links to other files go. It's the address of the folder in `RUNBOOKS_PATH`, and `RUNBOOKS_DIR`, with a `CHANGELOG.md` in it, is taken to be at that address too. The lab's changelog at the top of the repo has [its own](how-it-works.md#what-the-page-shows). |

## Alerts

| Variable | Default | What it does |
|---|---|---|
| `ALERTMANAGER_URL` | none | An Alertmanager to show firing alerts from, such as `http://alertmanager:9093`. Without it there's no alerts section. |
| `ALERTS_LINK` | none | Where "See all" in the bell's list goes, such as Grafana's alerting page |
| `NTFY_TOPIC_URL` | none | An ntfy topic to follow, such as `https://ntfy.sh/<topic>`, for [the bell's notifications](how-it-works.md#alerts). Needs `ALERTMANAGER_URL`. The topic name is a secret: set it from a Kubernetes Secret. |

## GitHub

| Variable | Default | What it does |
|---|---|---|
| `GITHUB_REPOS` | none | Repos to list [open issues](how-it-works.md#open-issues) for, as `owner/name`, separated by spaces |
| `GITHUB_USER` | none | Whose contribution graph to show. To count private work, turn on private contributions in the GitHub profile settings. |
| `GITHUB_TOKEN` | none | Needed for private repos: a fine-grained token with only `Issues: read` on them. If `RUNBOOKS_REPO` is set, it also needs read-only `Contents` on that repo. It needs `Contents` on private repos in [`UPDATES_RELEASES`](#updates) too. The releases of public repos there don't need a token, but it's sent if it's set. |
| `GITHUB_API_URL` | `https://api.github.com` | GitHub's API, where open issues, runbooks, and the latest release of each repo in [`UPDATES_RELEASES`](#updates) are read from. The contribution graph always comes from `github.com`. |

## Updates

[The updates icon](how-it-works.md#updates) needs `METRICS_URL`, and `updates_check_ok` in the metrics, even with no `updates_ready`.

| Variable | Default | What it does |
|---|---|---|
| `UPDATES` | none | `true` turns on the updates icon. Anything else leaves it off, and nothing is read for it. `true` without [`METRICS_URL`](#charts) logs a warning at startup, and leaves it off. |
| `UPDATES_RELEASES` | none | Where the releases of the apps in `updates_running` are, as `App=owner/name` entries separated by commas, such as `Talos=siderolabs/talos,Omni=siderolabs/omni`. The name can have spaces, and must match the `app` label exactly. Spaces around entries and a trailing comma are ignored. Each app can be in it once. Without it, only `updates_ready` is used. If it can't be read, the dashboard doesn't start, even with `UPDATES` off. |

## Server

| Variable | Default | What it does |
|---|---|---|
| `LISTEN` | `:8080` | The address the page is served on |
