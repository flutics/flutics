package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

type releaseLatest struct {
	Version      string `json:"version"`
	ChangelogURL string `json:"changelog_url"`
	Notes        string `json:"notes"`
}

func (u *Updater) checkRelease(ctx context.Context) error {
	url := strings.TrimSpace(u.Svc.Cfg.ReleaseURL)
	if url == "" {
		return fmt.Errorf("release url not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := u.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("release feed HTTP %d", resp.StatusCode)
	}
	var body releaseLatest
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&body); err != nil {
		return err
	}
	latest := strings.TrimPrefix(strings.TrimSpace(body.Version), "v")
	if latest == "" {
		return fmt.Errorf("release feed returned empty version")
	}
	current := u.runningVersion()
	image := u.Svc.Cfg.UpdateImage
	_, err = u.Svc.DB.Exec(ctx, `update flutics.update_check set checked_at = now(), image = $1, current_version = $2, latest_version = nullif($3, ''), last_error = '' where id = 1`,
		image, current, latest)
	return err
}
