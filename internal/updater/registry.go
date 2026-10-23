package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// splitImage splits a container image reference into registry host and repository path (no tag).
func splitImage(ref string) (registry, repo string) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "docker.io", ""
	}
	if i := strings.LastIndex(ref, ":"); i > 0 && !strings.Contains(ref[i+1:], "/") {
		ref = ref[:i]
	}
	parts := strings.Split(ref, "/")
	if len(parts) == 1 {
		return "docker.io", "library/" + parts[0]
	}
	if strings.Contains(parts[0], ".") || parts[0] == "localhost" {
		return parts[0], strings.Join(parts[1:], "/")
	}
	return "docker.io", strings.Join(parts, "/")
}

func normalizeRegistry(reg string) string {
	switch strings.ToLower(strings.TrimSpace(reg)) {
	case "docker.io", "registry-1.docker.io", "index.docker.io":
		return "docker.io"
	}
	return reg
}

type tagLister func(ctx context.Context, client *http.Client, image string) ([]string, error)

func listDockerHub(ctx context.Context, client *http.Client, _, repo string) ([]string, error) {
	parts := strings.Split(repo, "/")
	if len(parts) < 2 {
		return nil, fmt.Errorf("invalid docker hub repository %q", repo)
	}
	ns, name := parts[0], parts[1]
	var out []string
	page := fmt.Sprintf("https://hub.docker.com/v2/repositories/%s/%s/tags?page_size=100", url.PathEscape(ns), url.PathEscape(name))
	for page != "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, page, nil)
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode/100 != 2 {
			io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			return nil, fmt.Errorf("docker hub tags HTTP %d", resp.StatusCode)
		}
		var body struct {
			Next    string `json:"next"`
			Results []struct {
				Name string `json:"name"`
			} `json:"results"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&body); err != nil {
			resp.Body.Close()
			return nil, err
		}
		resp.Body.Close()
		for _, r := range body.Results {
			out = append(out, r.Name)
		}
		page = body.Next
	}
	return out, nil
}

func listOCIRegistry(ctx context.Context, client *http.Client, registry, repo string) ([]string, error) {
	base := "https://" + registry
	var names []string
	next := base + "/v2/" + repo + "/tags/list"
	for next != "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, next, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			return nil, fmt.Errorf("%s tags HTTP %d", registry, resp.StatusCode)
		}
		var doc struct {
			Tags  []string `json:"tags"`
			Links struct {
				Next string `json:"next"`
			} `json:"links"`
		}
		if err := json.Unmarshal(body, &doc); err != nil {
			return nil, err
		}
		names = append(names, doc.Tags...)
		next = doc.Links.Next
		if next == "" && strings.Contains(resp.Header.Get("Link"), "next") {
			// ponytail: ghcr uses RFC5988 Link headers; parse only rel=next when JSON links absent.
			next = parseLinkNext(resp.Header.Get("Link"), base)
		}
	}
	return names, nil
}

func parseLinkNext(link, base string) string {
	for _, part := range strings.Split(link, ",") {
		part = strings.TrimSpace(part)
		if !strings.Contains(part, `rel="next"`) {
			continue
		}
		if i := strings.Index(part, "<"); i >= 0 {
			j := strings.Index(part[i:], ">")
			if j > 1 {
				href := part[i+1 : i+j]
				if strings.HasPrefix(href, "/") {
					return base + href
				}
				return href
			}
		}
	}
	return ""
}

func fetchTags(ctx context.Context, client *http.Client, image string) ([]string, error) {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	reg, repo := splitImage(image)
	switch normalizeRegistry(reg) {
	case "docker.io":
		return listDockerHub(ctx, client, reg, repo)
	default:
		return listOCIRegistry(ctx, client, reg, repo)
	}
}
