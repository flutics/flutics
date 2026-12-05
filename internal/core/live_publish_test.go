package core

import (
	"strings"
	"testing"
)

func TestPublishRefusesCacheAndRealtimeUntilServed(t *testing.T) {
	f := setup(t)
	for _, section := range []string{"cache:\n  - { name: rates, ttl: 1m }\n", "realtime:\n  - { name: news }\n"} {
		_, err := f.publish(t, f.wsA, f.alice, "manifest: 1\nname: Live\nslug: live-app\n"+section)
		if err == nil || !strings.Contains(err.Error(), "not available") {
			t.Fatalf("%q: %v", section, err)
		}
	}
}
