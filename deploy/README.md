# Deploying corpus

Corpus is a single static Go binary. The reference deployment is:

- the binary at `/usr/local/bin/corpus`, run by **systemd** as an
  unprivileged system user;
- config and data colocated in `/var/lib/corpus` (one restic snapshot
  captures both consistently);
- **nginx** in front, with two virtual hosts: an internal one for the
  owner-facing web UI, and a public HTTPS one exposing only the MCP
  endpoint (so hosted agents like claude.ai can reach it);
- corpus itself listens on localhost only.

```
internet ──▶ nginx :443 (public vhost)  ──▶ 127.0.0.1:8081  (MCP, bearer auth)
VPN/LAN  ──▶ nginx (internal vhost)     ──▶ 127.0.0.1:8080  (web UI)
```

TLS certificates are deliberately out of scope here — provision and renew
them however you prefer and point the nginx configs at them. (If your web
UI hostname only resolves to an internal address, the DNS-01 ACME
challenge works without exposing anything; it also allows wildcard certs.)

## Steps

1. **Build** (on your workstation):

   ```sh
   make build        # CGO_ENABLED=0, static; embeds tzdata as fallback
   ```

2. **Create the user and directories** (on the server):

   ```sh
   useradd --system --home-dir /var/lib/corpus --shell /usr/sbin/nologin corpus
   mkdir -p /var/lib/corpus && chown corpus:corpus /var/lib/corpus && chmod 700 /var/lib/corpus
   ```

3. **Install the binary**:

   ```sh
   install -m 0755 build/corpus /usr/local/bin/corpus
   ```

   (Subsequent deploys: `make deploy HOST=yourserver` does build + rsync +
   restart.)

4. **Config**: copy `corpus.example.toml` to `/var/lib/corpus/corpus.toml`,
   set `bearer_token`, keep the default relative `data_dir = "data"` (the
   unit sets the working directory to `/var/lib/corpus`), and:

   ```sh
   chown corpus:corpus /var/lib/corpus/corpus.toml
   chmod 600 /var/lib/corpus/corpus.toml
   ```

5. **systemd**:

   ```sh
   cp deploy/corpus.service /etc/systemd/system/
   systemctl daemon-reload
   systemctl enable --now corpus
   ```

6. **nginx**: copy `deploy/nginx/corpus-web.conf` and
   `deploy/nginx/corpus-mcp.conf` into your nginx config directory
   (`sites-available`/`conf.d` per your distro), edit the addresses,
   hostnames, and certificate paths, then reload nginx.

7. **Backups**: snapshot `/var/lib/corpus` with restic on a timer. Past
   day-files never change, so snapshots stay small. The config (and its
   bearer token) is inside the backup set; restic's client-side encryption
   is what protects it — guard the restic repository password accordingly.

## Notes

- The bearer token is enforced by corpus itself, not nginx. A
  misconfigured vhost therefore never exposes an unauthenticated endpoint.
- Timezone data: the binary embeds a fallback tzdata copy, but the OS
  database in `/usr/share/zoneinfo` takes precedence when present — keep
  the `tzdata` package installed and updated on the server.
- Restarts are graceful (in-flight requests get 10s to drain), so
  `systemctl restart corpus` during a deploy is safe.
