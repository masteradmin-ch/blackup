package update

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// The files of a release (.github/workflows/release.yml).
const (
	fileBin     = "blackup-linux-amd64"
	fileUnit    = "blackup.service.in"
	fileGUI     = "blackup-gui-linux-amd64.AppImage"
	fileDesktop = "blackup-gui.desktop.in"
	fileIcon    = "blackup-gui.png"
	fileSums    = "SHA256SUMS"
)

// Files are the release files t needs, the same as install.sh takes.
func (t Target) Files() []string {
	f := []string{fileBin, fileUnit}
	if t.GUI {
		f = append(f, fileGUI, fileDesktop, fileIcon)
	}
	return f
}

const sumsMax = 1 << 20

var (
	fileMax int64 = 400 << 20
	// stallTimeout ends a download that delivers nothing for this long.
	stallTimeout = time.Minute
	sumLine      = regexp.MustCompile(`^([0-9a-f]{64})  ([^/\s]+)$`)
)

// Download gets the files of release tag into the folder dir and checks each
// one against the release's SHA256SUMS.
func Download(ctx context.Context, src Source, tag, dir string, files []string) error {
	var buf bytes.Buffer
	if err := src.fetch(ctx, tag, fileSums, &buf, sumsMax); err != nil {
		return err
	}
	sums := map[string]string{}
	for sc := bufio.NewScanner(&buf); sc.Scan(); {
		if m := sumLine.FindStringSubmatch(sc.Text()); m != nil {
			sums[m[2]] = m[1]
		}
	}
	for _, name := range files {
		if sums[name] == "" {
			return fmt.Errorf("%s is not listed in %s of %s", name, fileSums, tag)
		}
	}
	for _, name := range files {
		if err := src.download(ctx, tag, name, filepath.Join(dir, name), sums[name]); err != nil {
			return err
		}
	}
	return nil
}

func (s Source) download(ctx context.Context, tag, name, path, sum string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if err := s.fetch(ctx, tag, name, io.MultiWriter(f, h), fileMax); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sum {
		return fmt.Errorf("%s of %s does not match its checksum", name, tag)
	}
	return f.Close()
}

// fetch writes one release file to w, at most limit bytes.
func (s Source) fetch(ctx context.Context, tag, name string, w io.Writer, limit int64) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stall := time.AfterFunc(stallTimeout, func() { cancel(errors.New("the server stopped answering")) })
	defer stall.Stop()
	fail := func(err error) error {
		if c := context.Cause(ctx); c != nil {
			err = c
		}
		return fmt.Errorf("download of %s %s: %w", tag, name, err)
	}
	resp, err := s.get(ctx, s.BaseURL+"/"+tag+"/"+name)
	if err != nil {
		return fail(err)
	}
	defer resp.Body.Close()
	alive := readerFunc(func(p []byte) (int, error) {
		n, err := resp.Body.Read(p)
		stall.Reset(stallTimeout)
		return n, err
	})
	n, err := io.Copy(w, io.LimitReader(alive, limit+1))
	if err != nil {
		return fail(err)
	}
	if n > limit {
		return fail(errors.New("the file is larger than expected"))
	}
	return nil
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// noDowngrade refuses a redirect from https to anything else.
func noDowngrade(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("too many redirects")
	}
	if via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
		return errors.New("redirected to an unencrypted address")
	}
	return nil
}
