package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/bundler"
)

// MarketplaceOptions are the optional listing fields sent with a marketplace publish.
type MarketplaceOptions struct {
	Summary, Category, Description string
	Screenshots                    []string // file paths (png/jpeg)
}

// PublishMarketplace submits the app in dir to a Flutics marketplace
// (POST {baseURL}/marketplace/v1/publish) with a publisher token (flmp_…).
// The submission is queued for admin approval; it is not installed anywhere.
func PublishMarketplace(baseURL, token, dir string, o MarketplaceOptions) (map[string]any, error) {
	man, err := os.ReadFile(filepath.Join(dir, "flutics.yaml"))
	if err != nil {
		return nil, fmt.Errorf("read flutics.yaml: %w", err)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("manifest", "flutics.yaml")
	fw.Write(man)
	if _, err := bundler.Entry(dir); err == nil {
		bundle, err := bundler.Build(dir, true)
		if err != nil {
			return nil, err
		}
		fw, _ = mw.CreateFormFile("bundle", "app.js")
		fw.Write(bundle)
	}
	for k, v := range map[string]string{"summary": o.Summary, "category": o.Category, "description": o.Description} {
		if v != "" {
			mw.WriteField(k, v)
		}
	}
	for _, p := range o.Screenshots {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		h := make(map[string][]string)
		ct := http.DetectContentType(b)
		h["Content-Disposition"] = []string{fmt.Sprintf(`form-data; name="screenshot"; filename=%q`, filepath.Base(p))}
		h["Content-Type"] = []string{ct}
		pw, _ := mw.CreatePart(h)
		pw.Write(b)
	}
	mw.Close()
	req, err := http.NewRequest("POST", strings.TrimRight(baseURL, "/")+"/marketplace/v1/publish", &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "flutics-cli")
	res, err := (&http.Client{Timeout: 2 * time.Minute}).Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	if res.StatusCode >= 300 {
		msg, _ := out["error"].(string)
		if msg == "" {
			msg = HumanAPIStatus(res.StatusCode)
		}
		return nil, &APIError{Status: res.StatusCode, Msg: msg}
	}
	return out, nil
}
