package main

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

type rpmostree struct {
	*httptest.Server
	response []byte
}

func newRpmostree(response []byte) *rpmostree {
	r := &rpmostree{response: response}
	r.Server = httptest.NewServer(handler(r))
	return r
}

func handler(r *rpmostree) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		_, err := w.Write(r.response)
		if err != nil {
			slog.Log(context.Background(), slog.LevelError, "Error writing http response")
		}
	}
}

func expectMetrics(t *testing.T, c prometheus.Collector, fixture string) {
	// #nosec G304
	exp, err := os.Open(path.Join("test", fixture))
	if err != nil {
		t.Fatalf("Error opening fixture file %q: %v", fixture, err)
	}
	if err := testutil.CollectAndCompare(c, exp); err != nil {
		t.Fatal("Unexpected metrics returned:", err)
	}
}

func TestInvalidConfig(t *testing.T) {
	r := newRpmostree([]byte("not,enough,fields"))
	defer r.Close()

	e, _ := NewExporter(*slog.Default())

	expectMetrics(t, e, "invalid_config.metrics")
}

// From rpi02 on 2026-12-23 (45.20261222.0 -> 45.20261223.0), plus an added package. The removed
// perl-AutoLoader made the exporter panic on every scrape.
func TestFormatPkgDiff(t *testing.T) {
	buf := []byte(`{"ostree-commit-from":"5d99a79c","ostree-commit-to":"39450814","pkgdiff":[
		["perl-AutoLoader",1,{"PreviousPackage":["perl-AutoLoader","5.74-527.fc45","noarch"]}],
		["bootupd",2,{"PreviousPackage":["bootupd","0.3.2-1.fc45","aarch64"],"NewPackage":["bootupd","0.4.1-1.fc45","aarch64"]}],
		["htop",0,{"NewPackage":["htop","3.4.1-1.fc45","aarch64"]}]]}`)
	got, err := formatPkgDiff(buf)
	if err != nil {
		t.Fatal(err)
	}
	want := "perl-AutoLoader: 5.74-527.fc45 -> (none)\nbootupd: 0.3.2-1.fc45 -> 0.4.1-1.fc45\nhtop: (none) -> 3.4.1-1.fc45"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
