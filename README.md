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

If Patroni's REST API authentication (`restapi.authentication`) is enabled, the exporter can verify that **every
member of the cluster enforces it and accepts the same username and password**:

```bash
echo -n 'the-restapi-password' > /etc/patroni_exporter/password   # keep this file readable by the exporter only
./patroni_exporter --patroni.auth.enabled \
  --patroni.auth.username=patroni \
  --patroni.auth.password-file=/etc/patroni_exporter/password
```

| Flag | Description |
|---|---|
| `--patroni.auth.enabled` | Turn the check on (off by default). Requires a username and password, otherwise the exporter exits. |
| `--patroni.auth.username` | REST API username. Can also be set with `PATRONI_EXPORTER_AUTH_USERNAME`. |
| `--patroni.auth.password-file` | File holding the password. Can also be set with `PATRONI_EXPORTER_AUTH_PASSWORD`. There is deliberately no plain `--password` flag, it would be visible in the process list. |
| `--patroni.auth.interval` | How long to reuse the result of the check (default `1m`, `0` checks on every scrape). See below. |
| `--patroni.auth.allow-any-member-endpoint` | Also probe members whose `api_url` scheme or port differ from `--patroni.host` and `--patroni.port`. Off by default. |

Each check reads the member list from `GET /cluster` and sends two probes to each member's
`api_url`: one without credentials and one with them. The probe is `PATCH /config` with an empty body. Patroni checks
access before looking at the request, so this is answered with `401` when credentials are missing or wrong, and with
`400` once access is granted (an empty body is rejected before anything is read or changed, whether or not
authentication is enabled). `PATCH /config` is used instead of `POST /failsafe` because `/failsafe` skips the
`restapi.allowlist_include_members` check and would be answered with `403` from another member.

How often it runs, and how long it can take:
- **The result is cached for `--patroni.auth.interval` (default 1m)**, not recomputed on every scrape. A check sends 2 requests to every member, and each unauthenticated one is a deliberate `401` that Patroni may log and that a SIEM or fail2ban rule counting auth failures can pick up. With the exporter on every member of an N-member cluster, checking on every scrape would be 2N² requests per scrape interval across the cluster. Credentials rarely change, so a stale result is acceptable. A change shows up within one interval, and `patroni_cluster_auth_last_check_timestamp_seconds` tells you how old the result is. Set `--patroni.auth.interval=0` to check on every scrape.
- **A whole check runs under one deadline, `--patroni.timeout`** (member list and all probes together). Members that have not answered by then are reported as inconclusive (`member_probe_success 0`), so a check cannot make a scrape longer than the deadline. Keep `--patroni.timeout` well below Prometheus' `scrape_timeout`, because a timed-out scrape drops every metric, including `patroni_node_up`. A check that fails because the member list could not be fetched is not cached and is retried on the next scrape.

Notes:
- **Where credentials are sent.** `api_url` comes from Patroni's DCS, so anyone who can write there could point a member at a host they control. To limit that, the exporter only probes members whose scheme and port match `--patroni.host` and `--patroni.port`. Other members are skipped with a warning (and reported as `probe_success 0`), and nothing is sent to them, with or without credentials. Use `--patroni.auth.allow-any-member-endpoint` only if your members really listen elsewhere. This narrows the exposure, it doesn't remove it: a host on the same port is still probed, so only enable the check against a cluster and DCS you trust.
- Credentials are sent over plain HTTP when `--patroni.host` is `http://` (the RFC's Option 1). The exporter logs a warning about this once at startup.
- Patroni only protects write endpoints (restart, reload, switchover, ...). Read endpoints such as `/patroni` are always open.
- Run the exporter on a cluster member (the usual `--patroni.host=http://localhost`). With `restapi.allowlist_include_members: true` the other members then accept its probes. An exporter running elsewhere is blocked by the allowlist.
- A `403` (Patroni `restapi.allowlist` or a required client certificate) is reported as inconclusive. Allow the exporter's address, or the check cannot give a verdict for that member.
- Only plain HTTP basic auth is supported. mTLS (`restapi.verify_client`) and client certificates are not. Members with an `https` `api_url` must use a certificate the exporter trusts (on Linux, point `SSL_CERT_FILE` at your CA bundle if it is not in the system store).

### Metrics

| Metric | Labels | Description |
|---|---|---|
| `patroni_node_up` | | 1 if the Patroni API responded successfully, else 0 |
| `patroni_cluster_node_state` | `state`, `scope` | One-hot gauge of the node state (running, stopped, starting, crashed, ...) |
| `patroni_cluster_node_role` | `role`, `scope` | One-hot gauge of the node role (master, primary, replica, standby_leader, ...) |
| `patroni_cluster_node_static` | `version` | Constant 1, carries the Patroni version |

With `--patroni.auth.enabled`, these are also exposed:

| Metric | Labels | Description |
|---|---|---|
| `patroni_cluster_auth_synced` | | 1 only if every member was verified to enforce auth **and** accept the configured credentials. Alert on `== 0`. |
| `patroni_cluster_auth_member_enabled` | `member` | 1 if REST API auth is enabled on the member (it rejects unauthenticated requests), 0 if it accepts them |
| `patroni_cluster_auth_member_credentials_valid` | `member` | 1 if the member accepts the configured credentials, 0 if it rejects them (password or username differs) |
| `patroni_cluster_auth_member_probe_success` | `member` | 1 if both probes gave a conclusive answer. 0 for an unreachable member or a `403` |
| `patroni_cluster_auth_check_success` | | 1 if the member list could be fetched |
| `patroni_cluster_auth_last_check_timestamp_seconds` | | Unix time of the last check. The check is cached, so this can be older than the scrape |

`patroni_cluster_auth_synced` is 0 when a member could not be checked, so a member that is down also pushes it to 0.
Use `member_probe_success`, `member_enabled` and `member_credentials_valid` to tell a real mismatch from an unreachable node.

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
