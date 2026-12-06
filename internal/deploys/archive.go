package deploys

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/bundler"
)

const (
	maxArchive  = 20 << 20 // compressed download
	maxUnpacked = 64 << 20 // everything in the archive, used or not
	manifest    = "flutics.yaml"
)

// permanentError is a failure that retrying the same commit cannot fix.
type permanentError struct{ msg string }

func (e *permanentError) Error() string { return e.msg }

func permanent(format string, args ...any) error {
	return &permanentError{fmt.Sprintf(format, args...)}
}

var defaultHTTP = &http.Client{
	Timeout:       2 * time.Minute,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// download fetches the archive. The URL grants read access to the repository, so
// no error includes it.
func (s *Service) download(ctx context.Context, link, directory string) ([]byte, map[string]string, error) {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, nil, errors.New("archive link is not an https URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, nil, errors.New("could not build the archive request")
	}
	hc := s.HTTP
	if hc == nil {
		hc = defaultHTTP
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, nil, errors.New("could not download the archive")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("could not download the archive: HTTP %d", resp.StatusCode)
	}
	return readArchive(resp.Body, directory)
}

// capped fails with a permanent error once more than n bytes are read.
type capped struct {
	r    io.Reader
	n    int64
	what string
}

func (c *capped) Read(p []byte) (int, error) {
	if c.n < 0 {
		return 0, permanent("%s is too large", c.what)
	}
	n, err := c.r.Read(p)
	c.n -= int64(n)
	if c.n < 0 {
		return n, permanent("%s is too large", c.what)
	}
	return n, err
}

// readArchive reads the manifest and the src/ files of directory from a GitHub
// tar.gz into memory. Nothing is written to disk. Unsafe paths and files outside
// the manifest and src/ are ignored; a link there fails the deploy.
func readArchive(r io.Reader, directory string) ([]byte, map[string]string, error) {
	gz, err := gzip.NewReader(&capped{r: r, n: maxArchive, what: "archive"})
	if err != nil {
		return nil, nil, fmt.Errorf("read archive: %w", err)
	}
	tr := tar.NewReader(&capped{r: gz, n: maxUnpacked, what: "unpacked archive"})
	var man []byte
	files := map[string]string{}
	total := 0
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("read archive: %w", err)
		}
		// GitHub puts everything under one "owner-repo-sha/" directory.
		_, name, ok := strings.Cut(h.Name, "/")
		if !ok || name != path.Clean(name) || strings.Contains(name, "..") || strings.Contains(name, "\\") || path.IsAbs(name) {
			continue
		}
		if directory != "" {
			if name, ok = strings.CutPrefix(name, directory+"/"); !ok {
				continue
			}
		}
		if name != manifest && !strings.HasPrefix(name, "src/") {
			continue
		}
		if h.Typeflag == tar.TypeSymlink || h.Typeflag == tar.TypeLink {
			// Dropping it would publish a bundle that lacks what the author sees.
			return nil, nil, permanent("%s is a link; links are not deployed", name)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		if h.Size > bundler.MaxFileBytes {
			return nil, nil, permanent("%s is larger than 1 MB", name)
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			return nil, nil, fmt.Errorf("read archive: %w", err)
		}
		if name == manifest {
			man = b
			continue
		}
		total += len(b)
		files[name] = string(b)
		if len(files) > bundler.MaxFiles || total > bundler.MaxTotal {
			return nil, nil, permanent("src/ exceeds %d files or %d MB", bundler.MaxFiles, bundler.MaxTotal>>20)
		}
	}
	if man == nil {
		return nil, nil, permanent("no %s in the linked directory", manifest)
	}
	return man, files, nil
}
