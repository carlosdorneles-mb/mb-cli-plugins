package installer

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"software/internal/catalog"
)

// addZipApp adds a version whose zip holds Tool.app with a MARK file and a
// relative symlink, the shape of a framework inside an Electron app.
func (f *fixture) addZipApp(version, app string) {
	f.t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	file, err := w.Create("Tool.app/Contents/MARK")
	if err == nil {
		_, err = file.Write([]byte(version))
	}
	if err != nil {
		f.t.Fatal(err)
	}
	h := &zip.FileHeader{Name: "Tool.app/Contents/Current"}
	h.SetMode(os.ModeSymlink | 0o777)
	link, err := w.CreateHeader(h)
	if err == nil {
		_, err = link.Write([]byte("MARK"))
	}
	if err == nil {
		err = w.Close()
	}
	if err != nil {
		f.t.Fatal(err)
	}
	body := buf.Bytes()
	a := catalog.Artifact{URL: f.serveFile("tool-"+version+".zip", route{body: body}), Format: "zip", App: app, SHA256: sum(body)}
	f.sw.Versions[version] = catalog.Version{Source: "url", Artifacts: map[catalog.Platform]catalog.Artifact{testPlat: a}}
	f.svc.Catalog["tool"] = f.sw
}

func TestInstall_ZipApp_PlacesAppAndUpgrades(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addZipApp("1.0.0", "Tool")
	f.mustInstall(Request{Name: "tool"})
	f.addZipApp("2.0.0", "Tool")
	f.sw.Recommended = "2.0.0"
	f.svc.Catalog["tool"] = f.sw

	f.mustInstall(Request{Name: "tool"})

	app := filepath.Join(f.layout.Apps, "Tool.app")
	if got := f.appMark(f.layout.Apps); got != "2.0.0" {
		t.Fatalf("app mark = %q, want 2.0.0", got)
	}
	if b, err := os.ReadFile(filepath.Join(app, "Contents", "Current")); err != nil || string(b) != "2.0.0" {
		t.Fatalf("symlink inside the app = %q, %v", b, err)
	}
	rec, _ := f.record()
	if rec.App != app || rec.Version != "2.0.0" || len(rec.Links) != 0 {
		t.Fatalf("record = %+v, want App %s", rec, app)
	}
}

func TestInstall_ZipApp_WrongAppNameKeepsInstalledApp(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addZipApp("1.0.0", "Tool")
	f.mustInstall(Request{Name: "tool"})
	f.addZipApp("2.0.0", "Other")
	f.sw.Recommended = "2.0.0"
	f.svc.Catalog["tool"] = f.sw

	if _, err := f.install(Request{Name: "tool"}); err == nil || !strings.Contains(err.Error(), "has no Other.app") {
		t.Fatalf("err = %v, want missing app", err)
	}
	if got := f.appMark(f.layout.Apps); got != "1.0.0" {
		t.Fatalf("app mark = %q, want the installed 1.0.0 untouched", got)
	}
}
