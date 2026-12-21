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

### Metrics

| Metric | Labels | Description |
|---|---|---|
| `patroni_node_up` | | 1 if the Patroni API responded successfully, else 0 |
| `patroni_cluster_node_state` | `state`, `scope` | One-hot gauge of the node state (running, stopped, starting, crashed, ...) |
| `patroni_cluster_node_role` | `role`, `scope` | One-hot gauge of the node role (master, primary, replica, standby_leader, ...) |
| `patroni_cluster_node_static` | `version` | Constant 1, carries the Patroni version |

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
