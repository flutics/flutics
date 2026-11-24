package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// SignatureHeader carries the HMAC signature of outbound call_webhook requests:
//
//	Meadow-Signature: t=<unix seconds>,v1=<hex HMAC-SHA256(secret, "<t>.<body>")>
const (
	SignatureHeader        = "Meadow-Signature"
	FluticsSignatureHeader = "Flutics-Signature"
)

// SignWebhook returns the Meadow-Signature header value for body at time ts.
func SignWebhook(secret string, ts int64, body []byte) string {
	return SignWebhookOverlap([]string{secret}, ts, body)
}

// SignWebhookOverlap signs with every non-empty secret (rotation overlap).
func SignWebhookOverlap(secrets []string, ts int64, body []byte) string {
	if len(secrets) == 0 {
		return ""
	}
	parts := []string{"t=" + strconv.FormatInt(ts, 10)}
	for _, sec := range secrets {
		sec = strings.TrimSpace(sec)
		if sec == "" {
			continue
		}
		parts = append(parts, "v1="+mac(sec, ts, body))
	}
	if len(parts) == 1 {
		return ""
	}
	return strings.Join(parts, ",")
}

func mac(secret string, ts int64, body []byte) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(strconv.FormatInt(ts, 10)))
	h.Write([]byte("."))
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

// VerifyWebhook checks a Meadow-Signature header. tolerance bounds clock skew and replay (0 = 5 minutes).
func VerifyWebhook(secret, header string, body []byte, tolerance time.Duration) error {
	if tolerance == 0 {
		tolerance = 5 * time.Minute
	}
	var ts int64
	sigs := []string{}
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "t":
			ts, _ = strconv.ParseInt(v, 10, 64)
		case "v1":
			sigs = append(sigs, v)
		}
	}
	if ts == 0 || len(sigs) == 0 {
		return errors.New("malformed signature header")
	}
	if d := time.Since(time.Unix(ts, 0)); d > tolerance || d < -tolerance {
		return errors.New("signature timestamp outside tolerance")
	}
	want := mac(secret, ts, body)
	for _, s := range sigs {
		if hmac.Equal([]byte(s), []byte(want)) {
			return nil
		}
	}
	return errors.New("signature mismatch")
}
