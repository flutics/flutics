package typecheck

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/scaffold"
)

var exportRe = regexp.MustCompile(`^export (?:const|function|class|async function) ([A-Za-z_$][\w$]*)`)

func TestSDKTypesMatchesSDKExports(t *testing.T) {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	root := filepath.Join(filepath.Dir(file), "..", "..")
	sdkPath := filepath.Join(root, "web", "toolchain", "sdk.js")
	b, err := os.ReadFile(sdkPath)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for line := range strings.SplitSeq(string(b), "\n") {
		line = strings.TrimSpace(line)
		if m := exportRe.FindStringSubmatch(line); m != nil {
			names = append(names, m[1])
		}
	}
	if len(names) == 0 {
		t.Fatal("no exports in sdk.js")
	}
	decl := scaffold.SDKTypes
	var missing []string
	for _, n := range names {
		if n == "default" {
			if !strings.Contains(decl, "export default") {
				missing = append(missing, "default")
			}
			continue
		}
		// Named export must appear as export function/const/class Name
		if !regexp.MustCompile(`export (?:function|const|class|type) ` + regexp.QuoteMeta(n)).MatchString(decl) {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("SDKTypes missing exports from sdk.js: %s", strings.Join(missing, ", "))
	}
}
