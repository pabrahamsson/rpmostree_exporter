package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/alecthomas/kingpin/v2"
	"github.com/coreos/rpmostree-client-go/pkg/client"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/prometheus/common/promslog"
	"github.com/prometheus/common/promslog/flag"
	"github.com/prometheus/common/version"
	"github.com/prometheus/exporter-toolkit/web"
	webflag "github.com/prometheus/exporter-toolkit/web/kingpinflag"
)

const (
	namespace = "rpmostree"
)

var (
	clientID      = "rpmostree_exporter"
	rpmostreeInfo = prometheus.NewDesc(prometheus.BuildFQName(namespace, "version", "info"), "rpm-ostree info.", []string{"release_date", "version"}, nil)
	rpmostreeUp   = prometheus.NewDesc(prometheus.BuildFQName(namespace, "", "up"), "Was the last scrape of rpm-ostree successful.", nil, nil)
)

type Exporter struct {
	client           client.Client
	mutex            sync.RWMutex
	up               prometheus.Gauge
	totalScrapes     prometheus.Counter
	updatesAvailable prometheus.Gauge
	logger           slog.Logger
}

func NewExporter(logger slog.Logger) (*Exporter, error) {
	return &Exporter{
		client: client.NewClient(clientID),
		totalScrapes: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "exporter_scrapes_total",
			Help:      "Current total rpm-ostree scrapes.",
		}),
		up: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: namespace,
			Name:      "up",
			Help:      "Was the last scrape of rpm-ostree successful.",
		}),
		updatesAvailable: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: namespace,
			Name:      "updates_available",
			Help:      "Is there a staged rpm-ostree deployment available.",
		}),
		logger: logger,
	}, nil
}

// Describe describes all the metrics ever exported by the rpmostree exporter.
// It implements prometheus.Collector.
func (e *Exporter) Describe(ch chan<- *prometheus.Desc) {
	ch <- rpmostreeInfo
	ch <- rpmostreeUp
	ch <- e.totalScrapes.Desc()
}

// Collect fetches the metrics and delivers them as Prometheus metrics.
// It implements prometheus.Collector.
func (e *Exporter) Collect(ch chan<- prometheus.Metric) {
	e.mutex.Lock() // To protect metrics from concurrent collects.
	defer e.mutex.Unlock()

	up := e.scrape(ch)

	ch <- prometheus.MustNewConstMetric(rpmostreeUp, prometheus.GaugeValue, up)
	ch <- e.totalScrapes
}

func (e *Exporter) scrape(ch chan<- prometheus.Metric) (up float64) {
	e.totalScrapes.Inc()
	var err error
	var packages, bootedVersion, stagedVersion string

	if err = fetchUpdates(e.client, &packages, &bootedVersion, &stagedVersion); err != nil {
		return 0
	}

	value := float64(0)
	if stagedVersion != "" {
		value = 1
	}
	desc := prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "", "updates_available"), "Is there a staged rpm-ostree deployment available.", []string{"booted", "staged", "packages"}, nil)
	ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, value, []string{bootedVersion, stagedVersion, packages}...)

	return 1
}

type Diff struct {
	OstreeCommitFrom string              `json:"ostree-commit-from"`
	OstreeCommitTo   string              `json:"ostree-commit-to"`
	PkgDiff          [][]json.RawMessage `json:"pkgdiff"`
}

type Package struct {
	PreviousPackage []string
	NewPackage      []string
}

func newCmd(clientid string, args ...string) *exec.Cmd {
	// #nosec G204
	r := exec.Command("rpm-ostree", args...)
	r.Env = append(r.Env, "RPMOSTREE_CLIENT_ID", clientid)
	return r
}

func fetchUpdates(client client.Client, packages, bootedVersion, stagedVersion *string) error {
	status, err := client.QueryStatus()
	if err != nil {
		return err
	}

	booted, _ := status.GetBootedDeployment()
	staged := status.GetStagedDeployment()
	*bootedVersion = booted.Version
	if staged != nil {
		*stagedVersion = staged.Version
		c := newCmd(clientID, "db", "diff", "--format=json", booted.GetBaseChecksum(), staged.GetBaseChecksum())
		buf, err := c.Output()
		if err != nil {
			return err
		}

		if *packages, err = formatPkgDiff(buf); err != nil {
			return err
		}
	}

	return nil
}

// formatPkgDiff turns `rpm-ostree db diff --format=json` output into one "name: old -> new" line per
// package. Added packages have no PreviousPackage and removed ones no NewPackage: those show "(none)".
func formatPkgDiff(buf []byte) (string, error) {
	var diff Diff
	if err := json.Unmarshal(buf, &diff); err != nil {
		return "", err
	}

	pkgs := []string{}
	for _, pkg := range diff.PkgDiff {
		if len(pkg) < 3 {
			continue
		}
		var name string
		var p Package
		if err := json.Unmarshal(pkg[0], &name); err != nil {
			return "", err
		}
		if err := json.Unmarshal(pkg[2], &p); err != nil {
			return "", err
		}
		from, to := "(none)", "(none)"
		if len(p.PreviousPackage) > 1 {
			from = p.PreviousPackage[1]
		}
		if len(p.NewPackage) > 1 {
			to = p.NewPackage[1]
		}
		pkgs = append(pkgs, fmt.Sprintf("%s: %s -> %s", name, from, to))
	}
	return strings.Join(pkgs, "\n"), nil
}

func main() {
	webConfig := webflag.AddFlags(kingpin.CommandLine, ":8888")
	promslogConfig := &promslog.Config{}
	flag.AddFlags(kingpin.CommandLine, promslogConfig)
	kingpin.Version(version.Print("rpmostree_exporter"))
	kingpin.HelpFlag.Short('h')
	kingpin.Parse()
	logger := promslog.New(promslogConfig)

	logger.Info("Schtarrrrting!!")
	exporter, err := NewExporter(*logger)
	if err != nil {
		logger.Error("Error creating an exporter", slog.Any("error", err))
		os.Exit(1)
	}
	prometheus.MustRegister(exporter)

	http.Handle("/metrics", promhttp.Handler())
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_, err := w.Write([]byte(`<html>
    <head><title>RPM OStree Exporter</title></head>
    <body>
    <h1>RPM OStree Exporter</h1>
    <p><a href='/metrics'>Metrics</a></p>
    </body>
    </html>`))
		if err != nil {
			logger.Warn("Failed to write http redirect", slog.Any("warning", err))
		}
	})
	srv := &http.Server{
		ReadHeaderTimeout: 3 * time.Second,
	}
	if err := web.ListenAndServe(srv, webConfig, logger); err != nil {
		logger.Error("Error starting HTTP server", slog.Any("err", err))
		os.Exit(1)
	}
}
