[![CI](https://github.com/gopaytech/patroni_exporter/workflows/Main%20Deployment/badge.svg)][ci]
[![Go Report Card](https://goreportcard.com/badge/github.com/gopaytech/patroni_exporter)][goreportcard]
[![License](https://img.shields.io/badge/License-Apache%202.0-blue.svg)][license]

[ci]: https://github.com/gopaytech/patroni_exporter/actions?query=workflow%3A%22Main+Deployment%22+branch%3Amain
[goreportcard]: https://goreportcard.com/report/github.com/gopaytech/patroni_exporter
[license]: https://opensource.org/licenses/Apache-2.0

# Patroni Exporter for Prometheus
Simple server that scrapes Patroni stats and exports them via HTTP for Prometheus consumption.

## Getting Started

To run it:

```bash
./patroni_exporter [flags]
```

Help on flags:

```bash
./patroni_exporter --help
```

For more information check the [source code documentation][gdocs].

[gdocs]: http://godoc.org/github.com/gopaytech/patroni_exporter

## Usage

--patroni.host="http://localhost"
Specify Patroni API URL using the `--patroni.host` flag.
Specify Patroni API port using the `--patroni.port` flag.
```bash
./patroni_exporter --patroni.host="http://localhost" --patroni.port=8008
```

Specify the request timeout with `--patroni.timeout` (default `5s`).

### REST API authentication check

If Patroni's REST API authentication (`restapi.authentication`) is enabled, the exporter can check **its own node**: that
the node rejects requests without credentials, and that it accepts the username and password you configured. Run one
exporter per node, all with the same credential (for example rendered from Vault), and compare the nodes in Prometheus
to see whether the whole cluster is consistent.

```bash
echo -n 'the-restapi-password' > /etc/patroni_exporter/password   # keep this file readable by the exporter only
chmod 600 /etc/patroni_exporter/password
./patroni_exporter --patroni.host=http://localhost --patroni.auth.enabled \
  --patroni.auth.username=patroni \
  --patroni.auth.password-file=/etc/patroni_exporter/password
```

| Flag | Description |
|---|---|
| `--patroni.auth.enabled` | Turn the check on (off by default). Requires a username and password, otherwise the exporter exits. |
| `--patroni.auth.username` | REST API username. Can also be set with `PATRONI_EXPORTER_AUTH_USERNAME`. |
| `--patroni.auth.password-file` | File holding the password. Can also be set with `PATRONI_EXPORTER_AUTH_PASSWORD`. There is deliberately no plain `--password` flag, it would be visible in the process list. |

On every scrape the exporter sends two probes to the node it is pointed at (`--patroni.host` and `--patroni.port`), one
without credentials and one with them, and never to any other host. The probe is `PATCH /config` with an empty body.
Patroni checks access before looking at the request, so this is answered with `401` when credentials are missing or
wrong, and with `400` once access is granted (an empty body is rejected before anything is read or changed, whether or
not authentication is enabled). The two probes run under one deadline, `--patroni.timeout`. Keep it well below
Prometheus' `scrape_timeout`, because a timed-out scrape drops every metric, including `patroni_node_up`.

Notes:
- **Do not put credentials in `--patroni.host`** (`http://user:password@host`). Go would send them with the unauthenticated probe too, so a protected node would look unprotected. With `--patroni.auth.enabled` the exporter refuses to start in that case. Use `--patroni.auth.username` and `--patroni.auth.password-file`.
- **Redirects are not followed.** Patroni never answers with one, so a `3xx` from the configured address is treated as an error (`node_up 0`, `probe_success 0`) and nothing is sent on to another host. This keeps the credentials from being forwarded anywhere but the node you configured.
- **Patroni versions.** The probe relies on Patroni checking access before it reads the request: a missing or wrong credential gets `401`, and a granted one gets `400` for the empty body (`411` if no `Content-Length` is sent). Tested against Patroni 2.1.7, 3.0.0, 3.2.2, 3.3.8, 4.0.1, 4.0.12, 4.1.0, 4.1.6 and 5.0.0, with the same results. Other releases are expected to behave the same but were not run.
- The exporter logs a warning at startup if the password file can be read by group or others (any `0077` permission bit). It does not refuse to start. On a VM, make the file `0600` and owned by the exporter user. On Kubernetes, a Secret volume is mounted `0644` and owned by `root:root` by default. `defaultMode: 0400` is only right if the container runs as root: a non-root exporter could not read the file and would exit at startup. For a non-root pod, use `defaultMode: 0440` together with a matching `fsGroup`, for example `securityContext: {runAsUser: 65534, fsGroup: 65534}`. That is the secure arrangement there, but it still has the group read bit set, so the warning is expected and can be ignored in that case.
- Each scrape adds one unauthenticated probe, a deliberate `401` that Patroni may log, per node. With `--patroni.host=http://localhost` it comes from `127.0.0.1`.
- Run the exporter on the node itself. Probes from `127.0.0.1` pass the `restapi.allowlist: [127.0.0.1]` of the recommended setup. An exporter running elsewhere is blocked by the allowlist.
- A `403` (Patroni `restapi.allowlist` or a required client certificate) is inconclusive: no verdict is reported and `probe_success` is 0.
- The credential travels over HTTP to `--patroni.host`. For `localhost` it never leaves the machine. For a remote `http://` host the exporter logs a warning at startup.
- Patroni only protects write endpoints (restart, reload, switchover, ...). Read endpoints such as `/patroni` are always open.
- Only plain HTTP basic auth is supported. mTLS (`restapi.verify_client`) and client certificates are not. With an `https` `--patroni.host` the exporter must trust the certificate (on Linux, point `SSL_CERT_FILE` at your CA bundle if it is not in the system store).

### Metrics

| Metric | Labels | Description |
|---|---|---|
| `patroni_node_up` | | 1 if the Patroni API responded successfully, else 0 |
| `patroni_cluster_node_state` | `state`, `scope` | One-hot gauge of the node state (running, stopped, starting, crashed, ...) |
| `patroni_cluster_node_role` | `role`, `scope` | One-hot gauge of the node role (master, primary, replica, standby_leader, ...) |
| `patroni_cluster_node_static` | `version` | Constant 1, carries the Patroni version |

With `--patroni.auth.enabled`, these are also exposed for this node:

| Metric | Description |
|---|---|
| `patroni_node_auth_enabled` | 1 if REST API auth is enabled on the node (it rejects unauthenticated requests), 0 if it accepts them |
| `patroni_node_auth_credentials_valid` | 1 if the node accepts the configured credentials, 0 if it rejects them (the password or the username differs). **Only meaningful together with `patroni_node_auth_enabled`**: a node with auth disabled accepts any credential, so it reports 1 without the credential having been checked |
| `patroni_node_auth_probe_success` | 1 if both probes gave a conclusive answer. 0 for an unreachable node, a timeout or a `403` |

`enabled` and `credentials_valid` are only exposed when their probe gave a conclusive answer, so an unreachable node or a
`403` never looks like "auth disabled" or "wrong password".

#### Checking the whole cluster

Every exporter reports on its own node, so compare the nodes in Prometheus. Alerts that name the node:

```yaml
- alert: PatroniAuthDisabled
  expr: patroni_node_auth_enabled == 0
  for: 5m
- alert: PatroniAuthCredentialsRejected      # different password or username than the exporter's (a node with auth disabled never rejects, PatroniAuthDisabled covers it)
  expr: patroni_node_auth_credentials_valid == 0
  for: 5m
- alert: PatroniAuthCheckFailing             # no verdict: node down, timeout or 403
  expr: patroni_node_auth_probe_success == 0
  for: 5m
```

For one value per cluster there is nothing to relabel: `patroni_cluster_node_state` carries the cluster name as `scope`
and comes from the same scrape, so it can be joined to the auth metrics:

```yaml
- record: patroni:node_auth_ok               # 1 only if the node enforces auth AND accepts the credentials
  expr: patroni_node_auth_enabled * patroni_node_auth_credentials_valid
- record: patroni:node_scope                 # 1 per node, carrying its Patroni scope
  expr: max by (instance, scope) (patroni_cluster_node_state * 0 + 1)
- record: patroni:cluster_auth_synced        # 1 only if every node with a verdict is ok
  expr: min by (scope) (patroni:node_auth_ok * on(instance) group_left(scope) patroni:node_scope)
```

The `* 0 + 1` matters: when Patroni reports a state outside the known list, every one-hot series is 0, and a plain `max`
would turn the node into a 0 instead of just carrying its label. If you already attach a cluster label to your targets,
you can aggregate `by (that_label)` instead and skip the join. (These rules are covered by `promtool test rules`.)

A node without a verdict has no `patroni:node_auth_ok` series, and a node whose Patroni is down exports no state series,
so either one drops out of the `min`. Keep the `PatroniAuthCheckFailing` alert, and alert on a missing exporter
(`absent()` or a node count) to cover nodes that have no exporter at all.

If the credentials do not match on **every** node (`credentials_valid == 0` everywhere), the credential given to the
exporters is probably the one that is stale, so check it against Vault first. The exporter can only test the one
credential it holds.

If Patroni reports a state or role outside the known lists, all series for that metric are 0.

### Building

```bash
make build
```

### Testing

```bash
make test
```

## License

Apache License 2.0, see [LICENSE](https://github.com/gopaytech/patroni_exporter/blob/master/LICENSE).
