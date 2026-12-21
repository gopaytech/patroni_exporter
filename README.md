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

On every scrape the exporter reads the member list from `GET /cluster` and sends two probes to each member's
`api_url`: one without credentials and one with them. The probe is `PATCH /config` with an empty body. Patroni checks
access before looking at the request, so this is answered with `401` when credentials are missing or wrong, and with
`400` once access is granted (an empty body is rejected before anything is read or changed, whether or not
authentication is enabled). `PATCH /config` is used instead of `POST /failsafe` because `/failsafe` skips the
`restapi.allowlist_include_members` check and would be answered with `403` from another member.

Notes:
- Credentials are sent to the `api_url` of each member reported by Patroni, so only enable this against a cluster you trust.
- Patroni only protects write endpoints (restart, reload, switchover, ...). Read endpoints such as `/patroni` are always open.
- Run the exporter on a cluster member (the usual `--patroni.host=http://localhost`). With `restapi.allowlist_include_members: true` the other members then accept its probes. An exporter running elsewhere is blocked by the allowlist.
- A `403` (Patroni `restapi.allowlist` or a required client certificate) is reported as inconclusive. Allow the exporter's address, or the check cannot give a verdict for that member.
- Only plain HTTP basic auth is supported. mTLS (`restapi.verify_client`) and client certificates are not. Members with an `https` `api_url` must use a certificate the exporter trusts.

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
