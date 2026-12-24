package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

const (
	booted = `{"version":"1","checksum":"aaa","base-checksum":"base","booted":true}`
	staged = `{"version":"2","checksum":"bbb","staged":true}`

	failed = `# HELP rpmostree_exporter_scrapes_total Current total rpm-ostree scrapes.
# TYPE rpmostree_exporter_scrapes_total counter
rpmostree_exporter_scrapes_total 1
# HELP rpmostree_up Was the last scrape of rpm-ostree successful.
# TYPE rpmostree_up gauge
rpmostree_up 0
`
	updates = `# HELP rpmostree_updates_available Is there a staged rpm-ostree deployment available.
# TYPE rpmostree_updates_available gauge
rpmostree_updates_available`
)

// Runs the exporter against a fake rpm-ostree on PATH.
func TestCollect(t *testing.T) {
	ok := strings.Replace(failed, "rpmostree_up 0", "rpmostree_up 1", 1) + updates
	status := func(deployments ...string) string {
		return "status) echo '{\"deployments\":[" + strings.Join(deployments, ",") + "]}';;\n"
	}
	for name, tc := range map[string]struct{ cases, want string }{
		"no update": {status(booted), ok + `{booted="1",packages="",staged=""} 0` + "\n"},
		// db diff must compare base commits when packages are layered.
		"staged update": {
			status(staged, booted) + `db) [ "$*" = "db diff --format=json base bbb" ] || exit 1
echo '{"pkgdiff":[["htop",0,{"NewPackage":["htop","3.4.1","x86_64"]}]]}';;`,
			ok + `{booted="1",packages="htop: (none) -> 3.4.1",staged="2"} 1` + "\n",
		},
		"db diff fails":        {status(staged, booted) + "db) exit 1;;", failed},
		"status fails":         {"status) exit 1;;", failed},
		"not json":             {"status) echo nope;;", failed},
		"no booted deployment": {status(staged), failed},
		"hang":                 {"status) sleep 30;;", failed},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			script := "#!/bin/sh\n[ \"$RPMOSTREE_CLIENT_ID\" = rpmostree_exporter ] || exit 1\ncase $1 in\n" + tc.cases + "\nesac\n"
			// #nosec G306
			if err := os.WriteFile(filepath.Join(dir, "rpm-ostree"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
			if name == "hang" {
				old := scrapeTimeout
				scrapeTimeout = 200 * time.Millisecond
				defer func() { scrapeTimeout = old }()
			}

			e, _ := NewExporter(*slog.Default())
			start := time.Now()
			if err := testutil.CollectAndCompare(e, strings.NewReader(tc.want)); err != nil {
				t.Fatal(err)
			}
			if d := time.Since(start); d > 10*time.Second {
				t.Errorf("scrape took %s", d)
			}
		})
	}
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
