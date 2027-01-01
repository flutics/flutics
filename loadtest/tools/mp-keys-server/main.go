// Serves GET /marketplace/v1/keys for load-test marketplace signing (Ed25519).
package main

import (
	"encoding/base64"
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:19999", "listen address")
	pubFile := flag.String("pub", "", "raw ed25519 public key file (32 bytes)")
	flag.Parse()
	if *pubFile == "" {
		log.Fatal("missing -pub")
	}
	pub, err := os.ReadFile(*pubFile)
	if err != nil {
		log.Fatal(err)
	}
	if len(pub) != 32 {
		log.Fatalf("public key must be 32 bytes, got %d", len(pub))
	}
	kid := os.Getenv("LOADTEST_MP_KID")
	if kid == "" {
		kid = "loadtest-k1"
	}
	body, _ := json.Marshal(map[string]any{
		"keys": []map[string]string{{
			"kid":        kid,
			"alg":        "EdDSA",
			"public_key": base64.RawURLEncoding.EncodeToString(pub),
		}},
	})
	http.HandleFunc("/marketplace/v1/keys", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(body)
	})
	log.Printf("marketplace keys mock on http://%s/marketplace/v1/keys kid=%s", *addr, kid)
	log.Fatal(http.ListenAndServe(*addr, nil))
}
