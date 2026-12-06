package deploys

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/bundler"
)

type entry struct {
	name, body string
	typ        byte
}

func tarball(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Typeflag: e.typ, Mode: 0o644, Size: int64(len(e.body))}
		if e.typ == 0 {
			h.Typeflag = tar.TypeReg
		}
		if h.Typeflag == tar.TypeSymlink || h.Typeflag == tar.TypeLink {
			h.Linkname, h.Size = e.body, 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func names(m map[string]string) string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

func TestReadArchiveKeepsOnlySafeSources(t *testing.T) {
	data := tarball(t,
		entry{name: "o-r-abc/", typ: tar.TypeDir},
		entry{name: "o-r-abc/apps/crm/flutics.yaml", body: "slug: crm"},
		entry{name: "o-r-abc/apps/crm/src/main.tsx", body: "ok"},
		entry{name: "o-r-abc/apps/crm/src/lib/a.ts", body: "ok"},
		entry{name: "o-r-abc/apps/crm/package.json", body: "ignored"},
		entry{name: "o-r-abc/apps/other/src/main.tsx", body: "ignored"},
		entry{name: "o-r-abc/apps/crm/src/../../../etc/passwd", body: "no"},
		entry{name: "o-r-abc/apps/crm/src/..\\x.ts", body: "no"},
		entry{name: "/apps/crm/src/abs/../x.ts", body: "no"},
		entry{name: "o-r-abc/apps/other/src/link.ts", body: "/etc/passwd", typ: tar.TypeSymlink},
		entry{name: "o-r-abc/docs", body: "/etc", typ: tar.TypeSymlink},
	)
	man, files, err := readArchive(bytes.NewReader(data), "apps/crm")
	if err != nil {
		t.Fatal(err)
	}
	if string(man) != "slug: crm" || names(files) != "src/lib/a.ts,src/main.tsx" {
		t.Fatalf("manifest=%q files=%s", man, names(files))
	}
}

func TestReadArchiveRefusesLinksInSources(t *testing.T) {
	for name, e := range map[string]entry{
		"symlink":  {name: "r/apps/crm/src/assets", body: "../shared", typ: tar.TypeSymlink},
		"hardlink": {name: "r/apps/crm/src/hard.ts", body: "r/apps/crm/package.json", typ: tar.TypeLink},
	} {
		data := tarball(t, entry{name: "r/apps/crm/flutics.yaml", body: "x"}, e)
		_, _, err := readArchive(bytes.NewReader(data), "apps/crm")
		var p *permanentError
		if !errors.As(err, &p) || !strings.Contains(err.Error(), "is a link") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestReadArchiveLimits(t *testing.T) {
	noise := make([]byte, maxArchive+1<<20)
	if _, err := rand.Read(noise); err != nil {
		t.Fatal(err)
	}
	many := []entry{{name: "r/flutics.yaml", body: "x"}}
	for i := 0; i <= bundler.MaxFiles; i++ {
		many = append(many, entry{name: "r/src/f" + strings.Repeat("a", i%90) + string(rune('a'+i%26)) + string(rune('a'+i/26)) + ".ts", body: "x"})
	}
	big := strings.Repeat("a", bundler.MaxFileBytes+1)
	total := []entry{{name: "r/flutics.yaml", body: "x"}}
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		total = append(total, entry{name: "r/src/" + n + ".ts", body: big[:bundler.MaxFileBytes]})
	}
	for name, data := range map[string][]byte{
		"one file too large": tarball(t, entry{name: "r/src/a.ts", body: big}),
		"too many files":     tarball(t, many...),
		"sources too large":  tarball(t, total...),
		"unpacked too large": tarball(t, entry{name: "r/assets/zero", body: strings.Repeat("\x00", maxUnpacked+1)}),
		"download too large": tarball(t, entry{name: "r/assets/noise", body: string(noise)}),
		"no manifest":        tarball(t, entry{name: "r/src/main.tsx", body: "x"}),
	} {
		_, _, err := readArchive(bytes.NewReader(data), "")
		var p *permanentError
		if !errors.As(err, &p) {
			t.Errorf("%s: err = %v, want a permanent error", name, err)
		}
	}
}

func TestDownloadRefusesPlainHTTPAndRedirects(t *testing.T) {
	s := &Service{}
	if _, _, err := s.download(context.Background(), "http://example.test/a?token=x", ""); err == nil {
		t.Fatal("plain http was fetched")
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://elsewhere.test/", http.StatusFound)
	}))
	defer srv.Close()
	hc := srv.Client()
	hc.CheckRedirect = defaultHTTP.CheckRedirect
	s.HTTP = hc
	_, _, err := s.download(context.Background(), srv.URL+"/a?token=secret", "")
	if err == nil || !strings.Contains(err.Error(), "302") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("err = %v", err)
	}
}
