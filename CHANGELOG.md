# Changelog

### Collected changes — January 2, 2027

**New features:**
- [user] An updates icon beside the bell shows how many apps have a newer version, with a list of what's running and what's newer, from `updates_ready` and `updates_running` in the metrics and GitHub's latest releases (#24).
- [ops] `UPDATES=true` turns the updates icon on, and `UPDATES_RELEASES` says which GitHub repo each app in `updates_running` is released from. Both are in docs/settings.md (#24).

**Bug fixes:**
- [user] On the Runbooks page, "Edit on GitHub" and the relative links in the lab's changelog go from where that changelog is: the top of the repo, or the runbooks folder. "Edit on GitHub" used to go to the top even for one in the folder, and links in the top one went to the folder (#19).
- [user] Under "Open issues", the areas' colour bars line up in a row where some names take two lines, and rows of areas are 12 pixels apart instead of 3 (#20).
- [user] Two machines in the tray no longer show the same name on their cards. A node whose short name matches another machine's shows more of its name, only as much as it needs to tell them apart, such as pi-one and pi-two (#21).
- [internal] The page tests now fail if a node loses a start no other node shares, or if a dead Pi keeps its heat colour or is listed as too hot or as having a full disk (#21).
- [user] A runbook link whose address has a pair of parentheses, like `[the page](https://example.com/a_(b))`, now goes to the whole address, instead of stopping at the `)` and showing the rest as text (#23).

**Testing:**
- [internal] The polling tests check that the cluster's 5-minute and 30-second waits count from the end of a read, using a read slowed by 10 seconds, and that the tray's name is what NetBox is asked for. A shutdown test whose request never comes fails after 20 seconds, naming the source it waited for, instead of hanging until Go's 10-minute limit (#18).
- [internal] The Setup page's tests now notice the wrong Pi being sent, text that's there but hidden, a chosen Pi that joins the cluster on a refresh, the install part showing during a check, another Pi's drives being offered, the password or typed name not being cleared after a start, and an error from "Stop waiting" not showing (#22).
- [internal] The Markdown tests check that HTML stays text in inline code, before and inside bold, emphasis and links, and in the whole made-up runbook, and cover bare addresses before a comma, bare `http://` addresses, formatting inside bold, double-backtick code and a bulleted list followed by a numbered one (#23).
- [internal] The Pi card tests check that a card's details are headed with the node's full name when the card shows a shorter one, and that a machine outside the cluster keeps the start it shares with the nodes (#26).
- [internal] The Setup page's tests now send the middle one of three Pis, images and drives, so sending the first or the last in place of the chosen one fails them. They also check that the error, the stages, the title and hint, the drives hint, the "Type … to confirm" label, the last job's Pi and the count of Pis in the cluster can be seen; that a failed check says what's next; that picking another Pi clears the error; that Stop waiting's password goes once it worked; and that a name with a space inside it isn't accepted (#28).
- [internal] The page tests now check the last unchecked parts of the runbooks' Markdown (two bold parts, code blocks' blank lines and spaces, formatting in header cells, and HTML staying text in a few more places), and that a runbook's links to javascript:, data: and ftp: addresses show as text (#29).
- [internal] A shutdown test whose read is never cut short fails after 20 seconds, naming the path it was reading, instead of hanging until Go's 10-minute limit (#25).
- [internal] Tests now catch six mistakes in updates that none did before: a newer release adding a row for an app in `updates_ready` while the check isn't working, `UPDATES=TRUE` turning updates on, the metrics note giving when the check last worked, an app's name put in as HTML, the icon after the link menus, and its list staying open when it goes away (#30).
- [internal] The Setup page's tests now really fail its request to the dashboard, and send it an error 500 with a normal-looking answer, on the first request and after one that worked, so a page that showed no notice for either would fail them. They also catch the last job naming the first of three Pis, and the Runbooks page's tests catch a runbook's links to `http:` addresses being refused. The page tests' helper now says that only a function returning `null` fails a request, and that a plain `null` is sent as JSON (#31).

**Documentation:**
- [internal] The contributing guide lists all ten changelog groups in vetinari's order, adding Architecture, Testing and Code quality, and says Testing is for changes only to tests or how they're run (#27).
- [ops] How updates are worked out no longer says a release whose tag isn't numbers always leaves an app unchecked, and says an app in `UPDATES_RELEASES` but not `updates_running` is shown from `updates_ready` when it's there (#30).
- [ops] The rules for updates now say first that an app in `updates_ready` is shown from it, and are true in every case: when the check has never worked, when an app's release has never been read, and for versions that aren't numbers. The settings say that the token needs `Contents` on private repos in `UPDATES_RELEASES`, and the docs no longer say that the updates icon is never amber: only its number isn't (#32).

### Collected changes — January 1, 2027

**Improvements:**
- [internal] UniFi, the cluster, Alertmanager, the NetBox tray, GitHub issues, runbooks and contributions are all read by one tested loop, which logs only when reads start or stop failing. Intervals and log messages are unchanged. Notifications that arrive during the 2-second pause before an early alerts read no longer cause a second read, and a UniFi devices read cut short by shutdown is no longer stored (#3).

**Bug fixes:**
- [user] A notification that arrives during the 2-second pause before an early alerts read causes another read again, 2 seconds after the first read ends, so the bell catches up with it as it did before #3 (#4).
- [user] The Setup tab links to the runbooks whenever the Runbooks page is on, including when they come from `RUNBOOKS_REPO` without `RUNBOOKS_DIR` (#8).
- [user] Without `METRICS_URL`, the page says the charts and temperatures need it, rather than that VictoriaMetrics can't be read (#8).
- [user] A machine outside the cluster with no temperature says the temperature needs `METRICS_URL` when it isn't set, or can't be read from VictoriaMetrics right now, instead of "It isn't monitored yet." That message now shows only when the metrics were read and have nothing for it (#10).
- [user] The bell no longer lists notifications older than 12 hours when no new one has arrived since; with none left, it says there are none in the last 12 hours (#12).
- [user] The Runbooks page shows the runbooks from a GitHub repo that has no top-level `CHANGELOG.md`, instead of none (#9).
- [user] When the Runbooks page is off, its message says that neither `RUNBOOKS_REPO` nor `RUNBOOKS_DIR` is set, instead of naming only `RUNBOOKS_DIR` (#9).
- [user] On a phone, a repo's areas under "Open issues" go onto more rows when they don't fit on one, and a long area name breaks inside its button, so the main page no longer scrolls sideways when a repo's open issues span five or more areas. Where the areas fit on one row, the row looks as before (#17).

**Security:**
- [ops] The dashboard needs Go 1.26.12 or newer to build, which fixes 20 vulnerabilities in Go's standard library that it could reach with Go 1.26.5. An older Go on the Mac downloads it by itself, and the image build fails rather than use an older builder (#1).
- [ops] `make release` also runs `govulncheck` (the new `make vuln`), and doesn't push if it finds a vulnerability the code can reach or can't run. `govulncheck` is pinned to v1.11.0 and needs no install (#1).

**Infrastructure:**
- [internal] `make test-pages` opens every page in Chromium with made-up data, at the widths of a phone and a desktop, and checks for script errors, sideways scrolling and lists that open outside the window. `make release` and vetinari run it too, so a release now needs Node and Chromium. It runs 4 tests at a time, so that several agents can run it at once (#13).
- [ops] `make publish` builds and publishes the image from the Mac or Linux, so a release doesn't depend on GitHub Actions. It makes the same tags and platforms as GitHub's build, only from the newest commit on GitHub's `main`.

**Testing:**
- [internal] Tests now run the UniFi, cluster, alerts, NetBox tray and GitHub reads with their real clients against fake servers. They check when each source is read, what the page is given, what is logged, and that a read cut short by shutdown stores nothing. The tray's read moved into its own function so a test can call it, with no change to what it does (#5).
- [internal] The page tests check how the Runbooks page draws Markdown: links, bold, emphasis and code, headings, lists, tables, code blocks, and HTML that must stay text (#14).
- [internal] Page tests check what the Setup page shows in each state of an install, and what its buttons send (#15).
- [internal] `make test-pages` now checks the Pi cards on the main page: a working Pi, a dead one, missing readings, a recent restart, empty slots, machines outside the cluster or the tray, what a screen reader is told, and shortened names (#16).
- [internal] The page tests check the row of areas with six and ten areas and with a long area name, at 320 and 375 pixels, check that rows that fit stay one row as wide as before, and open an area on the second row (#17).

**Documentation:**
- [user] The README is a short front page: what the dashboard is, how to run it, and where everything else is. The settings, how it works, and how to contribute and release each have their own page in `docs/` (#6).
- [ops] The settings page says `GITHUB_TOKEN` also needs read-only Contents on `RUNBOOKS_REPO` when that is set, and lists `GITHUB_API_URL`, which was missing (#6).
- [ops] The docs explain each fact in one place, say what happens when the Kubernetes API, ntfy or GitHub's open issues can't be read, and correct what they said about the charts without `METRICS_URL` or `UNIFI_API_KEY`, when the gateway is tried, the bell when Alertmanager can't be read, "Online since", and which runbooks are downloaded (#7).
- [ops] The docs now say that when UniFi can't be read, the page keeps the last traffic and gateway numbers with the time they're from; that the bell lists up to 50 notifications, dropping those older than 12 hours when the next one arrives; and that `ALERTS_LINK` is where "See all" in the bell's list goes (#11).

### Collected changes — December 31, 2026

**New features:**
- [ops] The Runbooks page can read the runbooks and the lab's changelog straight from GitHub (`RUNBOOKS_REPO`), every 5 minutes, so a pushed change shows without rendering or syncing anything. Unchanged files aren't downloaded again; if GitHub can't be read, the last copy stays. The token needs read-only Contents on that repo.
- [ops] A Setup tab installs Talos on a Pi over the network, or checks its drives first, and shows the progress. Starting needs a password.
- [ops] The Setup tab can scan the network into NetBox right away.
- [ops] After an install, the Setup tab says that NetBox is updated by itself once the Pi joins the cluster.
- [user] A Runbooks page, behind the book icon, shows home-lab's runbooks, with a Copy button on each command. The Setup tab links to the ones for installing a Pi.
- [user] The cluster is drawn as the Pi tray in the rack, coloured by temperature. Clicking a Pi shows its CPU, memory, disk, uptime and what runs on it.
- [user] The tray's cards no longer draw each Pi's ports. Instead each card shows its boot drive (SD, USB or NVMe), CPU and memory bars, uptime and how many apps run on it, with rounded corners, a shadow and a lift on hover. On a phone the cards wrap instead of squeezing into one row.
- [user] A list of apps shows whether each is up and how much memory it uses, and a bar shows what the cluster's memory goes to.
- [user] A strip shows what needs attention, and only then: a Pi that's down and what ran on it, an app that's down, a pod that can't start, a failed job, a hot Pi or a nearly full disk.
- [ops] Slots come from NetBox (`NETBOX_URL`, `NETBOX_TOKEN`), so moving a Pi there moves it on the page. `APPS` sets which apps are listed.

**Improvements:**
- [user] The top bar is the same on every page, with the bell and all the menus. Before, Setup and Runbooks had only some of the icons.
- [user] The Runbooks page opens on what the lab is for, how changes are made and where to start. The text is `README.md` in the runbooks folder.
- [user] The Runbooks page also has the changelogs of the lab and of this dashboard, and lists both repos' open issues under "What's still open". The lab's comes from a `CHANGELOG.md` in the runbooks folder; the dashboard's is built in.
- [user] The Runbooks page has a search, at the right of its heading, which looks in the runbooks and both changelogs. Pressing / jumps to it.
- [user] Setup and Runbooks have the same large heading across the page as the main page. Search is at the right of the Runbooks one.
- [user] The Pi cards lead with the name and show the day's highest temperature beside the current one, in red from 80°. The drive type moved to the bottom line. Uptime shows there instead for a day after a restart, and always in the details below the tray.
- [user] The Setup page is simpler. Its heading shows how many Pis are in the cluster or ready to install, the last install, and an "Update now" button for NetBox (it was "Scan now"). Below is one job at a time: two steps to install, or the progress of an install. A check is optional, because an install makes the same checks before it erases anything.
- [user] The Setup page lists an install's steps newest first.
- [user] The Setup page says what to do when no Pi is free to install, how to add a new one, and what stands in the way for one that's in the cluster or has no image. Before, it showed greyed-out Pis and no reason.
- [ops] The Setup page no longer waits for NetBox: it shows the last list of Pis and renews it in the background. Starting an install still asks NetBox first.
- [user] A menu in the top bar is only as wide as what's in it.
- [user] The outage summary sits under "Online" and the last update, instead of below the graphs.
- [internal] The top bar is one component, `header.js`, with its own data at `/api/header`. Alerts moved there from `/api/data`.
- [user] The top bar has a home icon, then the bell and the menus. Setup is a gear on the right.
- [ops] While a node or app is down, the cluster is read every 30 seconds instead of every 5 minutes, so the page shows it recovering.
- [user] The pod count is gone from the cluster's heading; the apps and the attention strip say more.
- [internal] The code that saved history to a ConfigMap is gone from the Kubernetes client.

**Bug fixes:**
- [user] The Setup page's Look again button is no longer underlined like a link.

**Security:**
- [ops] The Setup tab won't install on a Pi that's in the cluster, or on any Pi while the cluster can't be read, and it refuses requests sent by other sites' pages.

**Infrastructure:**
- [ops] `NETINSTALL_URL` and `NETBOX_SYNC_URL` turn on the two halves of the Setup tab. The NetBox token has to be able to view interfaces too.
- [ops] `RUNBOOKS_DIR` turns on the Runbooks page, and `RUNBOOKS_URL` says where the files can be edited.

### Collected changes — December 30, 2026

**Breaking changes:**
- [ops] The dashboard keeps no history of its own: `HISTORY_CONFIGMAP` and `DATA_DIR` are gone. Set `METRICS_URL` to a VictoriaMetrics that collects the new `/metrics` page; the charts are drawn from it. History saved before the change isn't carried over.

**New features:**
- [user] The bell lists the last 12 hours of notifications from an ntfy topic (`NTFY_TOPIC_URL`), such as UniFi IPS alarms, and shows a dot for ones you haven't opened the list to see.
- [user] The bell updates within seconds of an alert firing or resolving: the server streams changes to the page (`/api/stream`), and a new ntfy message makes it read Alertmanager again at once.
- [ops] `/metrics` publishes the internet checks, the UniFi gateway readings and each UniFi device's connected state, uptime and firmware, for Grafana and alert rules.
- [user] After a restart, "Online since" is read back from the metrics instead of starting over.

**Improvements:**
- [ops] The internet is checked every minute (was every 10 seconds), and UniFi, Kubernetes and the alert list are read every 5 minutes (was 30 seconds). An outage now shows after about 2 minutes.
- [user] If the history can't be read, the page says so instead of showing empty charts.

### Collected changes — December 29, 2026

**New features:**
- [user] A bell in the links bar shows how many alerts are firing: red if any is critical, amber otherwise, and `?` if Alertmanager stops answering. Clicking it opens the list. Silenced, inhibited and always-on alerts are left out.
- [user] The last year of a GitHub contribution graph shows on the page.
- [user] Open GitHub issues show for each repo you choose, with a bar of issues by area and the next ones to do.

**Bug fixes:**
- [user] The contribution total counts private work in repos the token can't see. The graph now comes from the public GitHub profile page, and says so if it stops updating.

**Infrastructure:**
- [ops] `ALERTMANAGER_URL` turns alerts on, and `ALERTS_LINK` sets where "See all alerts" goes.
- [ops] `GITHUB_REPOS`, `GITHUB_USER` and `GITHUB_TOKEN` set up the GitHub sections. Private repos need a token with only `Issues: read`.

**Documentation:**
- [internal] The project has a changelog, and the README says how to add to it.

### Collected changes — December 28, 2026

**New features:**
- [user] The page shows the Kubernetes cluster's health: nodes, pods, and each node's CPU and memory, with the control plane and workers in separate sections.

**Improvements:**
- [user] The page is redesigned, with links in menus and an optional note beside each.
- [user] The page says when it last got data, and stops saying "Online" once that's out of date.
- [user] The latency, download and upload graphs sit beside the status, with units, times, averages, peaks and outages.
- [user] In the history, uptime is a timeline, the last speed test is two bars, and the gateway shows its CPU and memory.
- [user] The page keeps its look during an internet outage, because its font is built in.
- [ops] History can be kept in a ConfigMap (`HISTORY_CONFIGMAP`), so it no longer depends on one node's disk.

**Bug fixes:**
- [internal] Good history is never replaced by an empty one: nothing is saved until the saved copy has been read.

**Infrastructure:**
- [ops] Tests and the linter run on your own machine: `make release` pushes only if they pass. GitHub only builds and publishes the image, so don't push to `main` directly.
- [ops] Cluster health needs a service account that can `list` nodes, pods and node metrics.

### Collected changes — December 26, 2026

**New features:**
- [user] One page shows whether the home internet is up, with up to 7 days of latency, failed checks, traffic and gateway load, plus links to other home services.
- [user] The up or down status comes from the dashboard's own checks of three public servers, so it works without UniFi.

**Infrastructure:**
- [ops] Traffic and gateway load need a UniFi API key. Without one, only the internet checks run.
- [ops] Each push to `main` publishes a container image to ghcr.io.
- [ops] The Kubernetes manifests live in the home-lab repo, so rebuilding the cluster brings the dashboard back.

**Documentation:**
- [ops] The README says that past traffic doesn't load on UniFi Network 11.x, so the traffic graph starts when the dashboard does.
