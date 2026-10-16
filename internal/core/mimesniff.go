package core

import (
	"net/http"
	"path/filepath"
	"strings"
)

// sniffMIME checks declared and detected content types against an allowlist and optional extensions.
func sniffMIME(data []byte, filename string, allowed []string, extensions []string) (string, error) {
	if len(data) == 0 {
		return "", errf(400, "empty file")
	}
	detected := strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(data), ";")[0]))
	if t := audioMagic(data); t != "" {
		detected = t
	} else if detected == "video/webm" && mimeAllowed("audio/webm", allowed) {
		detected = "audio/webm"
	}
	allowed = normalizeMIMEList(allowed)
	if !mimeAllowed(detected, allowed) {
		return "", errf(400, "content type %q is not allowed", detected)
	}
	if len(extensions) > 0 && filename != "" {
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(filename)), ".")
		ok := false
		for _, e := range extensions {
			e = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(e)), ".")
			if e == ext {
				ok = true
				break
			}
		}
		if !ok {
			return "", errf(400, "file extension is not allowed")
		}
	}
	return detected, nil
}

func normalizeMIMEList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, m := range in {
		m = strings.ToLower(strings.TrimSpace(strings.Split(m, ";")[0]))
		if m != "" {
			out = append(out, m)
		}
	}
	return out
}

func audioMagic(b []byte) string {
	if len(b) >= 4 && b[0] == 0x1a && b[1] == 0x45 && b[2] == 0xdf && b[3] == 0xa3 {
		return "audio/webm"
	}
	if len(b) >= 4 && b[0] == 'O' && b[1] == 'g' && b[2] == 'g' && b[3] == 'S' {
		return "audio/ogg"
	}
	if len(b) >= 8 && b[4] == 'f' && b[5] == 't' && b[6] == 'y' && b[7] == 'p' {
		return "audio/mp4"
	}
	if len(b) >= 3 && b[0] == 'I' && b[1] == 'D' && b[2] == '3' {
		return "audio/mpeg"
	}
	if len(b) >= 2 && b[0] == 0xff && (b[1]&0xe0) == 0xe0 {
		return "audio/mpeg"
	}
	return ""
}
