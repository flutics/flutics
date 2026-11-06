package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/auth"
	"github.com/meadow-platform/meadow/internal/core"
)

func TestDeliveryCSVContentType(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	var tok struct {
		Token string `json:"token"`
		AppID string `json:"app_id"`
	}
	if st := owner.do("POST", "/api/v1/workspaces/ws-a/apps/fixture-crm/token", nil, &tok); st != 200 {
		t.Fatalf("token: %d", st)
	}
	csv := []byte("a,b\n1,2\n")
	u := e.srv.URL + "/api/v1/rt/apps/" + tok.AppID + "/deliveries?disp=attachment"
	req, _ := http.NewRequest("POST", u, bytes.NewReader(csv))
	req.Header.Set("Authorization", "Bearer "+tok.Token)
	req.Header.Set("Content-Type", "text/csv")
	req.Header.Set("X-Meadow-Filename", "out.csv")
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("upload: %d", res.StatusCode)
	}
	var out map[string]any
	json.NewDecoder(res.Body).Decode(&out)
	fileURL, _ := out["url"].(string)
	getRes, err := http.Get(fileURL)
	must(t, err)
	defer getRes.Body.Close()
	if getRes.StatusCode != 200 {
		t.Fatalf("get: %d", getRes.StatusCode)
	}
	ct := getRes.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "text/csv") {
		t.Fatalf("content-type %q", ct)
	}
}

func TestDeliveryHTTP(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	var tok struct {
		Token string `json:"token"`
		AppID string `json:"app_id"`
	}
	if st := owner.do("POST", "/api/v1/workspaces/ws-a/apps/fixture-crm/token", nil, &tok); st != 200 {
		t.Fatalf("token: %d", st)
	}
	pdf := []byte("%PDF-1.4\n% minimal\n")
	u := e.srv.URL + "/api/v1/rt/apps/" + tok.AppID + "/deliveries?disp=attachment"
	req, _ := http.NewRequest("POST", u, bytes.NewReader(pdf))
	req.Header.Set("Authorization", "Bearer "+tok.Token)
	req.Header.Set("Content-Type", "application/pdf")
	req.Header.Set("X-Meadow-Filename", "carne.pdf")
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("upload: %d", res.StatusCode)
	}
	var out map[string]any
	json.NewDecoder(res.Body).Decode(&out)
	fileURL, _ := out["url"].(string)
	if !strings.Contains(fileURL, "/api/v1/rt/deliveries/") {
		t.Fatalf("url %q", fileURL)
	}
	getRes, err := http.Get(fileURL)
	must(t, err)
	defer getRes.Body.Close()
	if getRes.StatusCode != 200 {
		t.Fatalf("get: %d", getRes.StatusCode)
	}
	if getRes.Header.Get("Content-Disposition") != `attachment; filename="carne.pdf"` {
		t.Fatalf("disp %q", getRes.Header.Get("Content-Disposition"))
	}
	if getRes.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("nosniff")
	}
	body, _ := io.ReadAll(getRes.Body)
	if !bytes.Equal(body, pdf) {
		t.Fatalf("body mismatch")
	}
}

func TestDeliveryAuth(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	var tok struct {
		Token string `json:"token"`
		AppID string `json:"app_id"`
	}
	owner.do("POST", "/api/v1/workspaces/ws-a/apps/fixture-crm/token", nil, &tok)
	otherTok, _, _ := auth.SignAppTokenWithLinkEpoch(e.svc.Cfg.Secret, e.users["owner"].ID, "00000000-0000-0000-0000-000000000099", e.wsA.ID, "", e.svc.SharesEpoch(ctx, e.wsA.ID))
	u := e.srv.URL + "/api/v1/rt/apps/" + tok.AppID + "/deliveries?disp=attachment"
	req, _ := http.NewRequest("POST", u, bytes.NewReader([]byte("%PDF-1.4\n")))
	req.Header.Set("Authorization", "Bearer "+otherTok)
	req.Header.Set("Content-Type", "application/pdf")
	req.Header.Set("X-Meadow-Filename", "x.pdf")
	res, _ := http.DefaultClient.Do(req)
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatalf("want 403 wrong app token, got %d", res.StatusCode)
	}
	anon := e.anon()
	resp := anon.req("POST", "/api/v1/rt/apps/"+tok.AppID+"/deliveries?disp=attachment", bytes.NewReader([]byte("%PDF")), "application/pdf")
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("anon: %d", resp.StatusCode)
	}
}

func TestDeliverySizeAndType(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	var tok struct {
		AppID string `json:"app_id"`
		Token string `json:"token"`
	}
	owner.do("POST", "/api/v1/workspaces/ws-a/apps/fixture-crm/token", nil, &tok)
	post := func(ct string, body []byte) int {
		u := e.srv.URL + "/api/v1/rt/apps/" + tok.AppID + "/deliveries?disp=inline"
		req, _ := http.NewRequest("POST", u, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok.Token)
		req.Header.Set("Content-Type", ct)
		req.Header.Set("X-Meadow-Filename", "f.bin")
		res, _ := http.DefaultClient.Do(req)
		res.Body.Close()
		return res.StatusCode
	}
	if post("application/exe", []byte("MZ")) != 400 {
		t.Fatal("bad mime")
	}
	big := make([]byte, core.DeliveryMaxBytes+1)
	if post("application/pdf", big) != 400 {
		t.Fatal("size")
	}
}

func TestDeliveryFilenameQueryParam(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	var tok struct {
		Token string `json:"token"`
		AppID string `json:"app_id"`
	}
	if st := owner.do("POST", "/api/v1/workspaces/ws-a/apps/fixture-crm/token", nil, &tok); st != 200 {
		t.Fatalf("token: %d", st)
	}
	pdf := []byte("%PDF-1.4\n")
	u := e.srv.URL + "/api/v1/rt/apps/" + tok.AppID + "/deliveries?disp=attachment&filename=" + url.QueryEscape("report.pdf")
	req, _ := http.NewRequest("POST", u, bytes.NewReader(pdf))
	req.Header.Set("Authorization", "Bearer "+tok.Token)
	req.Header.Set("Content-Type", "application/pdf")
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("upload: %d", res.StatusCode)
	}
	var out map[string]any
	json.NewDecoder(res.Body).Decode(&out)
	fileURL, _ := out["url"].(string)
	getRes, err := http.Get(fileURL)
	must(t, err)
	defer getRes.Body.Close()
	if getRes.Header.Get("Content-Disposition") != `attachment; filename="report.pdf"` {
		t.Fatalf("disp %q", getRes.Header.Get("Content-Disposition"))
	}
}

func TestDeliveryCORSPreflight(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	var tok struct {
		AppID string `json:"app_id"`
	}
	if st := owner.do("POST", "/api/v1/workspaces/ws-a/apps/fixture-crm/token", nil, &tok); st != 200 {
		t.Fatalf("token: %d", st)
	}
	u := e.srv.URL + "/api/v1/rt/apps/" + tok.AppID + "/deliveries?disp=attachment"
	req, _ := http.NewRequest("OPTIONS", u, nil)
	req.Header.Set("Origin", e.svc.Cfg.ContentURL)
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Headers", "authorization,content-type,x-meadow-filename")
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	defer res.Body.Close()
	if res.StatusCode != 204 {
		t.Fatalf("status %d", res.StatusCode)
	}
	allow := res.Header.Get("Access-Control-Allow-Headers")
	if !strings.Contains(strings.ToLower(allow), "x-meadow-filename") {
		t.Fatalf("allow-headers %q", allow)
	}
}

func TestDeliveryExpiredURL(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	var tok struct {
		AppID string `json:"app_id"`
		Token string `json:"token"`
	}
	owner.do("POST", "/api/v1/workspaces/ws-a/apps/fixture-crm/token", nil, &tok)
	u := e.srv.URL + "/api/v1/rt/apps/" + tok.AppID + "/deliveries?disp=inline"
	req, _ := http.NewRequest("POST", u, bytes.NewReader([]byte("%PDF-1.4\n")))
	req.Header.Set("Authorization", "Bearer "+tok.Token)
	req.Header.Set("Content-Type", "application/pdf")
	req.Header.Set("X-Meadow-Filename", "a.pdf")
	res, _ := http.DefaultClient.Do(req)
	var out map[string]any
	json.NewDecoder(res.Body).Decode(&out)
	res.Body.Close()
	fileURL, _ := out["url"].(string)
	parsed, _ := url.Parse(fileURL)
	q := parsed.Query()
	q.Set("exp", "1")
	parsed.RawQuery = q.Encode()
	getRes, _ := http.Get(parsed.String())
	getRes.Body.Close()
	if getRes.StatusCode != 403 {
		t.Fatalf("expired: %d", getRes.StatusCode)
	}
}
