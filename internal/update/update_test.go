package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The test binary doubles as the released programs: copied under the name
// medic it prints a version, and as Medic it keeps running like the app.
func TestMain(m *testing.M) {
	switch strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") {
	case "medic":
		fmt.Println(os.Getenv("MEDIC_TEST_PRINTS"))
		os.Exit(0)
	case "Medic":
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func self(t *testing.T) []byte {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func put(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o755); err != nil {
		t.Fatal(err)
	}
}

func archiveName() string {
	if runtime.GOOS == "windows" {
		return "medic_windows_" + nativeArch() + ".zip"
	}
	return "medic_macos_" + nativeArch() + ".tar.gz"
}

func targz(t *testing.T, name string, data []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&b, gzip.BestSpeed)
	w := tar.NewWriter(gz)
	_ = w.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(data)), Typeflag: tar.TypeReg})
	_, _ = w.Write(data)
	w.Close()
	gz.Close()
	return b.Bytes()
}

func zipped(t *testing.T, name string, data []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, _ := w.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
	_, _ = f.Write(data)
	w.Close()
	return b.Bytes()
}

// dist makes a folder of release files whose medic prints "medic VERSION".
func dist(t *testing.T, version string) string {
	t.Helper()
	t.Setenv("MEDIC_TEST_PRINTS", "medic "+version)
	dir := t.TempDir()
	data := targz(t, "medic", self(t))
	if runtime.GOOS == "windows" {
		data = zipped(t, "medic.exe", self(t))
	}
	put(t, filepath.Join(dir, archiveName()), data)
	sum(t, dir)
	return dir
}

// sum writes SHA256SUMS for the files in dir.
func sum(t *testing.T, dir string) {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	var b strings.Builder
	for _, e := range entries {
		if e.Name() != "SHA256SUMS" {
			data, _ := os.ReadFile(filepath.Join(dir, e.Name()))
			fmt.Fprintf(&b, "%x  %s\n", sha256.Sum256(data), e.Name())
		}
	}
	put(t, filepath.Join(dir, "SHA256SUMS"), []byte(b.String()))
}

func serve(t *testing.T, h http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	oldClient, oldReleases := client, releases
	client, releases = srv.Client(), srv.URL+"/releases"
	t.Cleanup(func() { srv.Close(); client, releases = oldClient, oldReleases })
	return srv.URL
}

func wantError(t *testing.T, err error, text string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), text) {
		t.Errorf("got error %v, want one with %q", err, text)
	}
}

func TestNeeded(t *testing.T) {
	for _, tt := range []struct {
		current, latest string
		want            bool
	}{
		{"0.7.0", "0.8.0", true}, {"0.9.0", "0.10.0", true}, {"0.7.0", "0.7.1", true}, {"0.7.9", "1.0.0", true},
		{"0.8.0", "0.8.0", false}, {"0.8.1", "0.8.0", false}, {"1.0.0", "0.9.9", false},
		{"dev", "0.8.0", true}, {"0.7.0-3-gabc", "0.8.0", true}, {"dev", "dev", false},
	} {
		if got := Needed(tt.current, tt.latest); got != tt.want {
			t.Errorf("Needed(%s, %s) = %v", tt.current, tt.latest, got)
		}
	}
	if !IsRelease("0.8.0") || IsRelease("dev") {
		t.Error("IsRelease is wrong")
	}
}

func TestLatestDownloadsAndReplaces(t *testing.T) {
	files := dist(t, "1.2.3")
	serve(t, func(w http.ResponseWriter, r *http.Request) {
		name, ok := strings.CutPrefix(r.URL.Path, "/releases/download/v1.2.3/")
		switch {
		case r.URL.Path == "/releases/latest":
			http.Redirect(w, r, "/releases/tag/v1.2.3", http.StatusFound)
		case ok:
			// GitHub redirects downloads to another host.
			http.Redirect(w, r, "/cdn/"+name, http.StatusFound)
		default:
			http.ServeFile(w, r, filepath.Join(files, filepath.Base(r.URL.Path)))
		}
	})
	ctx := context.Background()
	r, err := Latest(ctx, t.TempDir())
	if err != nil || r.Version != "1.2.3" {
		t.Fatalf("Latest: %+v, %v", r, err)
	}
	if NotesURL(r.Version) != releases+"/tag/v1.2.3" {
		t.Error(NotesURL(r.Version))
	}

	bin := "medic"
	if runtime.GOOS == "windows" {
		bin = "medic.exe"
	}
	target := filepath.Join(t.TempDir(), bin)
	put(t, target, []byte("old"))
	s, err := r.StageCommand(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(target); string(got) != "old" {
		t.Error("staging changed the installed medic")
	}
	if err := s.Apply(); err != nil {
		t.Fatal(err)
	}
	s.Discard()
	if err := r.verify(ctx, target); err != nil {
		t.Error(err)
	}
	if left, _ := os.ReadDir(filepath.Dir(target)); len(left) != 1 {
		t.Errorf("left files behind: %v", left)
	}

	if _, err := r.StageCommand(ctx, filepath.Join(t.TempDir(), "missing", bin)); err == nil {
		t.Error("staged into a folder that does not exist")
	}
}

func TestLatestFails(t *testing.T) {
	ctx := context.Background()
	for _, location := range []string{"", "/releases", "/releases/tag/nightly", "/releases/tag/v1.2.3-rc1"} {
		serve(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", location)
			w.WriteHeader(http.StatusFound)
		})
		_, err := Latest(ctx, t.TempDir())
		wantError(t, err, "GitHub answered")
	}
	serve(t, nil)
	client = &http.Client{} // does not trust the server
	_, err := Latest(ctx, t.TempDir())
	wantError(t, err, "cannot look up")
	releases = ":"
	if _, err := Latest(ctx, t.TempDir()); err == nil {
		t.Error("no error for a bad address")
	}
}

func TestFromRefuses(t *testing.T) {
	ctx := context.Background()
	from := func(dir string) error { _, err := From(ctx, dir, t.TempDir()); return err }

	dir := dist(t, "1.2.3")
	r, err := From(ctx, dir, t.TempDir())
	if err != nil || r.Version != "1.2.3" {
		t.Fatalf("%+v, %v", r, err)
	}
	r.command, r.Version = "", "1.2.4"
	_, err = r.Command(ctx)
	wantError(t, err, "is 1.2.3 instead of 1.2.4")

	t.Setenv("MEDIC_TEST_PRINTS", "something else")
	wantError(t, from(dir), "does not run")

	f, _ := os.OpenFile(filepath.Join(dir, archiveName()), os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString("pwned")
	f.Close()
	wantError(t, from(dir), "checksum mismatch")

	put(t, filepath.Join(dir, archiveName()), []byte("not an archive"))
	sum(t, dir)
	wantError(t, from(dir), "cannot unpack")

	os.Remove(filepath.Join(dir, archiveName()))
	wantError(t, from(dir), "cannot download "+archiveName())
	sum(t, dir)
	wantError(t, from(dir), "no entry for")
	os.Remove(filepath.Join(dir, "SHA256SUMS"))
	wantError(t, from(dir), "cannot download SHA256SUMS")
	wantError(t, from("http://example.com"), "not a folder or an https:// address")
}

func TestOnlyHTTPS(t *testing.T) {
	url := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/plain/SHA256SUMS" {
			http.Redirect(w, r, "http://example.com/SHA256SUMS", http.StatusFound)
			return
		}
		http.NotFound(w, r)
	})
	_, err := From(context.Background(), url+"/plain", t.TempDir())
	wantError(t, err, "refusing the redirect")
	_, err = From(context.Background(), url+"/gone/", t.TempDir())
	wantError(t, err, "404")
}

func TestUnpack(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	tgz, z := filepath.Join(dir, "a.tar.gz"), filepath.Join(dir, "a.zip")
	put(t, tgz, targz(t, "medic", []byte("x")))
	put(t, z, zipped(t, "medic.exe", []byte("x")))
	for archive, name := range map[string]string{tgz: "medic", z: "medic.exe"} {
		if err := unpack(archive, name, out); err != nil {
			t.Error(err)
		}
		if got, _ := os.ReadFile(out); string(got) != "x" {
			t.Errorf("%s: got %q", archive, got)
		}
		if unpack(archive, "other", out) == nil {
			t.Errorf("%s: no error for a missing file", archive)
		}
	}
	put(t, z, []byte("no zip"))
	for _, archive := range []string{z, filepath.Join(dir, "missing.tar.gz")} {
		if unpack(archive, "medic", out) == nil {
			t.Errorf("%s: no error", archive)
		}
	}
}
