package web

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// The UI is embedded without a build step, so a moved asset in index.html that
// was not embedded would only fail at runtime in the browser. Guard it here.
func TestIndexAssetsAreEmbedded(t *testing.T) {
	index, err := fs.ReadFile(FS, "static/index.html")
	if err != nil {
		t.Fatalf("read index: %v", err)
	}
	re := regexp.MustCompile(`(?:href|src)="(/[^"]+\.(?:css|js))"`)
	matches := re.FindAllStringSubmatch(string(index), -1)
	if len(matches) == 0 {
		t.Fatal("no local stylesheet/script references found in index.html")
	}
	for _, m := range matches {
		asset := strings.TrimPrefix(m[1], "/")
		if _, err := fs.Stat(FS, "static/"+asset); err != nil {
			t.Errorf("index.html references missing embedded asset %q: %v", m[1], err)
		}
	}
}

func TestEmbeddedAssetsAreNonEmpty(t *testing.T) {
	assets, err := fs.Glob(FS, "static/css/*.css")
	if err != nil {
		t.Fatal(err)
	}
	scripts, err := fs.Glob(FS, "static/js/**/*.js")
	if err != nil {
		t.Fatal(err)
	}
	if len(assets) == 0 || len(scripts) == 0 {
		t.Fatalf("expected CSS and JS assets, got %d scripts and %d stylesheets", len(scripts), len(assets))
	}
	for _, asset := range append(assets, scripts...) {
		info, err := fs.Stat(FS, asset)
		if err != nil {
			t.Errorf("stat %s: %v", asset, err)
			continue
		}
		if info.Size() == 0 {
			t.Errorf("embedded asset %s is empty", asset)
		}
	}
}
