package entry

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/meadow-platform/meadow/internal/auth"
	"github.com/meadow-platform/meadow/internal/client"
)

type cliCallback struct {
	code string
	err  error
}

// browserLogin returns ok=false when no browser opener is available.
func browserLogin(cfg *client.Config) (token, tokenID string, user map[string]any, ok bool, err error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", "", nil, false, fmt.Errorf("start local login listener: %w", err)
	}
	defer listener.Close()

	state, err := auth.NewURLToken(32)
	if err != nil {
		return "", "", nil, false, err
	}
	verifier, err := auth.NewURLToken(32)
	if err != nil {
		return "", "", nil, false, err
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	redirectURI := "http://" + listener.Addr().String() + "/callback"
	callbacks := make(chan cliCallback, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /callback", func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("state")), []byte(state)) != 1 {
			http.Error(w, "Invalid Meadow login state. Return to the CLI and try again.", http.StatusBadRequest)
			return
		}
		code := r.URL.Query().Get("code")
		if code == "" {
			callbacks <- cliCallback{err: errors.New("authorization response did not contain a code")}
			http.Error(w, "Meadow authorization failed. Return to the CLI.", http.StatusBadRequest)
			return
		}
		select {
		case callbacks <- cliCallback{code: code}:
		default:
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte("Meadow CLI authorized. You can close this tab.\n"))
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go server.Serve(listener)
	defer server.Close()

	endpoint, err := url.Parse(strings.TrimRight(cfg.URL, "/") + "/cli/authorize")
	if err != nil {
		return "", "", nil, false, fmt.Errorf("invalid Meadow URL: %w", err)
	}
	q := endpoint.Query()
	q.Set("redirect_uri", redirectURI)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	endpoint.RawQuery = q.Encode()
	opened, err := openBrowser(endpoint.String())
	if err != nil {
		return "", "", nil, false, err
	}
	if !opened {
		return "", "", nil, false, nil
	}
	fmt.Fprintln(os.Stderr, "Waiting for browser authorization…")
	select {
	case result := <-callbacks:
		if result.err != nil {
			return "", "", nil, false, result.err
		}
		c := client.New(cfg)
		c.Token = ""
		token, tokenID, user, err = c.ExchangeCLIAuthCode(result.code, verifier)
		return token, tokenID, user, true, err
	case <-time.After(2 * time.Minute):
		return "", "", nil, false, errors.New("browser login timed out")
	}
}

func openBrowser(target string) (bool, error) {
	var name string
	var args []string
	if configured := strings.Fields(os.Getenv("BROWSER")); len(configured) > 0 {
		name, args = configured[0], configured[1:]
	} else {
		switch runtime.GOOS {
		case "darwin":
			name = "open"
		case "windows":
			name, args = "rundll32", []string{"url.dll,FileProtocolHandler"}
		default:
			name = "xdg-open"
		}
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return false, nil
	}
	args = append(args, target)
	cmd := exec.Command(path, args...)
	if err := cmd.Start(); err != nil {
		return false, nil
	}
	go func() { _ = cmd.Wait() }()
	return true, nil
}
