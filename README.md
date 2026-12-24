# rpmostree_exporter

A [Prometheus](https://prometheus.io) exporter for [rpm-ostree](https://coreos.github.io/rpm-ostree/) systems.
It shows whether an update is staged, meaning ready for the next reboot, and which packages it changes.

## Install

Download the binary for your machine (`amd64` or `arm64`) and the checksum file from the
[latest release](https://github.com/pabrahamsson/rpmostree_exporter/releases/latest), then:

```sh
sha256sum --check --ignore-missing rpmostree_exporter_checksums.txt
sudo install -m 0755 rpmostree_exporter_linux_amd64 /usr/local/bin/rpmostree_exporter
```

The exporter runs `rpm-ostree`, so it must run on the host itself. It does not need root.

Example systemd unit, `/etc/systemd/system/rpmostree_exporter.service`:

```ini
[Unit]
Description=rpm-ostree Prometheus exporter
After=network.target

[Service]
ExecStart=/usr/local/bin/rpmostree_exporter
DynamicUser=yes
Restart=always

[Install]
WantedBy=multi-user.target
```

## Usage

The exporter listens on port 8888 and serves metrics at `/metrics`. Useful flags:

| Flag | Default | Description |
|---|---|---|
| `--web.listen-address` | `:8888` | Address to listen on. Can be repeated. |
| `--web.config.file` | | [Config file](https://github.com/prometheus/exporter-toolkit/blob/master/docs/web-configuration.md) for TLS or basic auth. |
| `--log.level` | `info` | `debug`, `info`, `warn` or `error`. |
| `--log.format` | `logfmt` | `logfmt` or `json`. |

Run with `--help` for the full list. By default there is no TLS or authentication, and the metrics
include package names and versions.

Prometheus scrape config:

```yaml
scrape_configs:
  - job_name: rpmostree
    static_configs:
      - targets: ["host.example.com:8888"]
```

A scrape gives up on `rpm-ostree` after 8 seconds and can take about 9 in total, so keep `scrape_timeout`
at 10 seconds (the default) or more.

## Metrics

| Metric | Type | Description |
|---|---|---|
| `rpmostree_up` | gauge | `1` if the last scrape of rpm-ostree worked, otherwise `0`. The reason is logged. |
| `rpmostree_updates_available` | gauge | `1` if an update is staged, otherwise `0`. Missing when `rpmostree_up` is `0`. |
| `rpmostree_exporter_scrapes_total` | counter | Number of scrapes since the exporter started. |

`rpmostree_updates_available` has these labels:

- `booted`: the running OS version
- `staged`: the staged OS version, empty if there is none
- `packages`: one `name: old -> new` line per changed package, with `(none)` for added or removed packages

Example alert rules:

```yaml
groups:
  - name: rpmostree
    rules:
      - alert: RpmOstreeRebootNeeded
        expr: rpmostree_updates_available == 1
        for: 1d
        annotations:
          summary: "{{ $labels.instance }} has {{ $labels.staged }} staged, reboot to apply it"
      - alert: RpmOstreeScrapeFailed
        expr: rpmostree_up == 0
        for: 15m
        annotations:
          summary: "The exporter on {{ $labels.instance }} can't read rpm-ostree"
```

## Development

```sh
make VERSION=dev   # build bin/rpmostree_exporter_linux_{amd64,arm64}
make gotest        # run the tests; rpm-ostree is not needed
```

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org).
[release-please](https://github.com/googleapis/release-please) uses them to create releases.

## License

[Apache License 2.0](LICENSE)
