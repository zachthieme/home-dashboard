# home-dashboard

One page that shows whether the home internet is up, with up to 7 days of latency, failed checks, traffic and gateway load, plus links to other home services. One Go binary with no dependencies.

## Where the data comes from

| Data | Source |
|---|---|
| Up/down, latency, failed checks | The dashboard connects to three public servers every 10 seconds. This needs nothing from UniFi. |
| Traffic, gateway CPU and memory, clients, last speed test | The UDM's Network app, every 30 seconds, using an API key |
| Past traffic at startup | The UDM's own 5-minute and hourly history |

- **Outage:** every server fails twice in a row while the gateway still answers. If the gateway doesn't answer either, the page says "Can't tell", because the fault is inside the network.
- **UniFi API:** Ubiquiti's documented API has no WAN latency, speed test or traffic history, so this uses the endpoints behind the UniFi web app (`stat/health` and `stat/report`). A UniFi update could change them. The internet checks would keep working.
- **History:** it's kept in memory and saved to `DATA_DIR` every 5 minutes. In the cluster that's an `emptyDir`, so it survives a container restart but not a new pod. After that, only traffic comes back, from UniFi.

## Settings

| Variable | Default | |
|---|---|---|
| `LINKS` | none | One `Name=URL` per line |
| `UNIFI_API_KEY` | none | Without it, only the internet checks run |
| `UNIFI_URL`, `UNIFI_SITE` | `https://10.0.0.1`, `default` | |
| `UNIFI_CERT_SHA256` | none | Fingerprint of the UDM's certificate. Without it the certificate isn't checked. |
| `PROBE_TARGETS` | `1.1.1.1:443 8.8.8.8:443 9.9.9.9:443` | Separated by spaces |
| `GATEWAY_ADDR` | `10.0.0.1:443` | |
| `DATA_DIR` | none | Where history is saved |
| `LISTEN` | `:8080` | |

## Run it on the Mac

```bash
make run     # http://localhost:8080
make test
make lint
```

## Deploy to theverse-lab

Pushing to `main` builds `ghcr.io/zachthieme/home-dashboard`. The first time, make the package public on GitHub (or add a pull secret), or the cluster can't pull it.

```bash
kubectl apply -f deploy/home-dashboard.yaml

# The API key: copy it, then run this. It stays out of git and shell history.
kubectl -n home-dashboard create secret generic unifi \
  --from-file=api-key=<(pbpaste) \
  --from-literal=cert-sha256="$(openssl s_client -connect 10.0.0.1:443 </dev/null 2>/dev/null \
    | openssl x509 -noout -fingerprint -sha256 | cut -d= -f2)"
kubectl -n home-dashboard rollout restart deployment/home-dashboard

# Optional: open the Hubble UI to the home network. It has no login.
kubectl apply -f deploy/hubble-nodeport.yaml
```

(That's for bash or zsh. In fish, run `bash` first.)

The dashboard is then at `http://10.0.40.14:30080`, or port 30080 on any other node. It has no login either. If the UDM's certificate changes, UniFi data stops and the log shows the new fingerprint: recreate the secret.
