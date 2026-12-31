package core

import (
	"fmt"
	"sync"
	"testing"
)

func concurrentAppYAML(slug string) string {
	return fmt.Sprintf(`
manifest: 1
name: %s
slug: %s
tables:
  items:
    columns:
      title: { type: text, required: true }
    rls:
      select: "true"
      insert: "true"
`, slug, slug)
}

func TestPublishConcurrentDifferentApps(t *testing.T) {
	f := setup(t)
	perms := f.perms(t, f.owner, f.wsA)
	const apps = 4
	const rounds = 5
	errs := make([]error, apps*rounds)
	for r := 0; r < rounds; r++ {
		var wg sync.WaitGroup
		for i := 0; i < apps; i++ {
			wg.Add(1)
			go func(r, i int) {
				defer wg.Done()
				slug := fmt.Sprintf("conc-%d-%d", r, i)
				yaml := concurrentAppYAML(slug)
				_, errs[r*apps+i] = f.s.Publish(ctx, PublishInput{
					WorkspaceID: f.wsA.ID, ManifestYAML: []byte(yaml), Bundle: []byte("x"),
					ActorID: f.owner.ID, Perms: perms, Trigger: "test",
				})
			}(r, i)
		}
		wg.Wait()
	}
	fail := 0
	for _, err := range errs {
		if err != nil {
			fail++
			t.Logf("publish error: %v", err)
		}
	}
	if fail > 0 {
		t.Fatalf("%d/%d parallel publishes failed", fail, len(errs))
	}
}
