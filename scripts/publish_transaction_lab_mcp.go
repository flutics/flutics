// One-off: publish examples/transaction-lab via remote MCP (same as publish_app).
//
//	MEADOW_URL=https://meadow-demo.onrender.com \
//	MEADOW_TOKEN=mdw_pat_... \
//	MEADOW_WORKSPACE=acme-sales \
//	go run ./scripts/publish_transaction_lab_mcp.go
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type bearer struct{ tok string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if b.tok != "" {
		r.Header.Set("Authorization", "Bearer "+b.tok)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func main() {
	url := os.Getenv("MEADOW_URL")
	if url == "" {
		url = "https://meadow-demo.onrender.com"
	}
	tok := os.Getenv("MEADOW_TOKEN")
	if tok == "" {
		fmt.Fprintln(os.Stderr, "MEADOW_TOKEN is required (personal access token from Settings → API tokens)")
		os.Exit(1)
	}
	ws := os.Getenv("MEADOW_WORKSPACE")
	if ws == "" {
		ws = "acme-sales"
	}
	root := filepath.Join("examples", "transaction-lab")
	manifest, err := os.ReadFile(filepath.Join(root, "meadow.yaml"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	mainTS, err := os.ReadFile(filepath.Join(root, "src", "main.tsx"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	ctx := context.Background()
	tr := &mcp.StreamableClientTransport{Endpoint: url + "/mcp", HTTPClient: &http.Client{Transport: bearer{tok}}}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "publish-script", Version: "1"}, nil).Connect(ctx, tr, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "connect:", err)
		os.Exit(1)
	}
	defer cs.Close()

	dry, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "publish_app",
		Arguments: map[string]any{
			"workspace": ws,
			"manifest":  string(manifest),
			"files": map[string]string{
				"src/main.tsx": string(mainTS),
			},
			"dry_run": true,
		},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "dry_run:", err)
		os.Exit(1)
	}
	printResult("dry_run", dry)

	pub, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "publish_app",
		Arguments: map[string]any{
			"workspace": ws,
			"manifest":  string(manifest),
			"files": map[string]string{
				"src/main.tsx": string(mainTS),
			},
		},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "publish:", err)
		os.Exit(1)
	}
	printResult("publish", pub)
}

func printResult(label string, r *mcp.CallToolResult) {
	if r.IsError {
		fmt.Fprintf(os.Stderr, "%s error:\n", label)
	}
	for _, c := range r.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			fmt.Println(t.Text)
			var m map[string]any
			if json.Unmarshal([]byte(t.Text), &m) == nil {
				if slug, _ := m["slug"].(string); slug != "" {
					fmt.Printf("\nOpen app: %s (workspace %s)\n", slug, os.Getenv("MEADOW_WORKSPACE"))
				}
			}
		}
	}
	if r.IsError {
		os.Exit(1)
	}
}
