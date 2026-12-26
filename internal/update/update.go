// Package update finds medic's latest release and replaces the installed
// medic command, and Medic.app on a Mac, with it.
//
// Everything is downloaded, checked against the release's SHA256SUMS and run
// once before anything installed changes: Stage* does that part, and a
// Staged.Apply only renames files.
package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// releases is where medic is published.
var releases = "https://github.com/f-bahesna/medic/releases"

// NotesURL is the page that says what is new in version.
func NotesURL(version string) string { return releases + "/tag/v" + version }

var client = &http.Client{Transport: transport()}

func transport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 30 * time.Second
	return t
}

// Release is a published version and where its files are.
type Release struct {
	Version string
	base    string // URL or folder that holds the files
	work    string // temporary folder for downloads
	sums    map[string]string
	command string // the checked medic, once downloaded
}

// Latest looks up the latest release on GitHub. work is a temporary folder.
func Latest(ctx context.Context, work string) (*Release, error) {
	// releases/latest redirects to releases/tag/v1.2.3.
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, releases+"/latest", nil)
	if err != nil {
		return nil, err
	}
	noFollow := *client
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := noFollow.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot look up the latest version: %w", err)
	}
	resp.Body.Close()
	_, tag, _ := strings.Cut(resp.Header.Get("Location"), "/releases/tag/")
	version, ok := strings.CutPrefix(tag, "v")
	if _, valid := parse(version); !ok || !valid {
		return nil, fmt.Errorf("cannot look up the latest version: GitHub answered %s", resp.Status)
	}
	return &Release{Version: version, base: releases + "/download/v" + version, work: work}, nil
}

// From uses the release files in a folder or at an https URL instead of
// GitHub. The version is what the medic in there says it is.
func From(ctx context.Context, base, work string) (*Release, error) {
	r := &Release{base: strings.TrimRight(base, "/"), work: work}
	_, err := r.Command(ctx)
	return r, err
}

var number = regexp.MustCompile(`^(\d{1,9})\.(\d{1,9})\.(\d{1,9})$`)

func parse(version string) (n [3]int, ok bool) {
	m := number.FindStringSubmatch(version)
	if m == nil {
		return n, false
	}
	for i := range n {
		n[i], _ = strconv.Atoi(m[i+1])
	}
	return n, true
}

// IsRelease reports whether version is a release, not a local build.
func IsRelease(version string) bool { _, ok := parse(version); return ok }

// Needed reports whether latest should replace current: a newer release, or
// any other version when one of them is a local build, which has no order.
func Needed(current, latest string) bool {
	c, ok1 := parse(current)
	l, ok2 := parse(latest)
	if !ok1 || !ok2 {
		return current != latest
	}
	for i := range c {
		if c[i] != l[i] {
			return l[i] > c[i]
		}
	}
	return false
}

// open reads one of the release's files.
func (r *Release) open(ctx context.Context, name string) (io.ReadCloser, error) {
	if info, err := os.Stat(r.base); err == nil && info.IsDir() {
		return os.Open(filepath.Join(r.base, name))
	}
	u, err := url.Parse(r.base + "/" + name)
	if err != nil || u.Scheme != "https" {
		return nil, fmt.Errorf("%s is not a folder or an https:// address", r.base)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	secure := *client
	secure.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) > 10 {
			return errors.New("refusing the redirect")
		}
		return nil
	}
	resp, err := secure.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("%s: %s", u, resp.Status)
	}
	return resp.Body, nil
}

// download saves a release file in the work folder, only if it matches its
// line in SHA256SUMS.
func (r *Release) download(ctx context.Context, name string) (string, error) {
	if r.sums == nil {
		f, err := r.open(ctx, "SHA256SUMS")
		if err != nil {
			return "", fmt.Errorf("cannot download SHA256SUMS: %w", err)
		}
		defer f.Close()
		text, err := io.ReadAll(io.LimitReader(f, 1<<20))
		if err != nil {
			return "", fmt.Errorf("cannot download SHA256SUMS: %w", err)
		}
		r.sums = map[string]string{}
		for _, line := range strings.Split(string(text), "\n") {
			if f := strings.Fields(line); len(f) == 2 {
				r.sums[strings.TrimPrefix(f[1], "*")] = strings.ToLower(f[0])
			}
		}
	}
	want := r.sums[name]
	if want == "" {
		return "", fmt.Errorf("SHA256SUMS has no entry for %s", name)
	}
	src, err := r.open(ctx, name)
	if err != nil {
		return "", fmt.Errorf("cannot download %s: %w", name, err)
	}
	defer src.Close()
	path := filepath.Join(r.work, name)
	hash := sha256.New()
	if err := write(path, io.TeeReader(src, hash), 0o600); err != nil {
		return "", fmt.Errorf("cannot download %s: %w", name, err)
	}
	if hex.EncodeToString(hash.Sum(nil)) != want {
		return "", fmt.Errorf("checksum mismatch for %s, refusing to install it", name)
	}
	return path, nil
}

func write(path string, src io.Reader, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, src)
	return errors.Join(err, f.Close())
}

// Command downloads the medic command for this computer, checks it and
// returns where it is.
func (r *Release) Command(ctx context.Context) (string, error) {
	if r.command != "" {
		return r.command, nil
	}
	archive, bin := fmt.Sprintf("medic_macos_%s.tar.gz", nativeArch()), "medic"
	if runtime.GOOS == "windows" {
		archive, bin = fmt.Sprintf("medic_windows_%s.zip", nativeArch()), "medic.exe"
	}
	path, err := r.download(ctx, archive)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(r.work, "command")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	target := filepath.Join(dir, bin)
	if err := unpack(path, bin, target); err != nil {
		return "", fmt.Errorf("cannot unpack %s: %w", archive, err)
	}
	if err := r.verify(ctx, target); err != nil {
		return "", err
	}
	r.command = target
	return target, nil
}

// unpack writes the file called name in a .tar.gz or .zip to target.
func unpack(archive, name, target string) error {
	if strings.HasSuffix(archive, ".zip") {
		z, err := zip.OpenReader(archive)
		if err != nil {
			return err
		}
		defer z.Close()
		f, err := z.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		return write(target, f, 0o755)
	}
	data, err := os.ReadFile(archive)
	if err != nil {
		return err
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	t := tar.NewReader(gz)
	for {
		h, err := t.Next()
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if h.Name == name && h.Typeflag == tar.TypeReg {
			return write(target, t, 0o755)
		}
	}
}

// verify runs a downloaded medic, which must work here and be the version
// the release promises. With no version known yet, it sets it.
func (r *Release) verify(ctx context.Context, medic string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, medic, "--version").Output()
	version, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "medic ")
	if err != nil || !ok || version == "" {
		return errors.New("the downloaded medic does not run on this computer, refusing to install it")
	}
	if r.Version == "" {
		r.Version = version
	}
	if version != r.Version {
		return fmt.Errorf("the downloaded medic is %s instead of %s, refusing to install it", version, r.Version)
	}
	return nil
}

// Staged is a checked new version next to the installed one.
type Staged struct {
	Apply   func() error // puts it in place, or leaves the old one there
	Discard func()       // removes what is left of it; always call it
}

// StageCommand puts the new medic next to the installed one at target.
func (r *Release) StageCommand(ctx context.Context, target string) (*Staged, error) {
	src, err := r.Command(ctx)
	if err != nil {
		return nil, err
	}
	in, err := os.Open(src)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	next := filepath.Join(filepath.Dir(target), ".medic.new")
	if runtime.GOOS == "windows" {
		next += ".exe"
	}
	if err := write(next, in, 0o755); err != nil {
		os.Remove(next)
		return nil, fmt.Errorf("cannot write next to %s: %w", target, err)
	}
	return &Staged{
		Apply:   func() error { return replaceCommand(next, target) },
		Discard: func() { os.Remove(next) },
	}, nil
}
