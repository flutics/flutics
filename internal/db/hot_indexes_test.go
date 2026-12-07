package db_test

import (
	"context"
	"testing"

	"github.com/flutics/flutics/internal/testdb"
)

func TestHotPathIndexes(t *testing.T) {
	pool, _, _ := testdb.Open(t, "hot_idx")
	for _, name := range []string{
		"workspace_members_user_idx", "group_members_user_idx", "org_members_user_idx", "sessions_user_idx",
		"api_tokens_user_idx", "app_imports_exporter_idx", "apps_folder_idx", "events_app_idx",
	} {
		var n int
		if err := pool.QueryRow(context.Background(),
			`select count(*) from pg_indexes where schemaname='flutics' and indexname=$1`, name).Scan(&n); err != nil || n != 1 {
			t.Errorf("index %s missing (n=%d err=%v)", name, n, err)
		}
	}
}
