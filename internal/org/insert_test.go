package org

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

func TestInsertUUIDPrecedence(t *testing.T) {
	acme := ID(uuid.MustParse("00000000-0000-0000-0000-0000000000ac"))
	bg := context.Background()
	for name, c := range map[string]struct {
		ctx  context.Context
		cell bool
		want uuid.UUID
		err  error
	}{
		"org and system: org wins": {WithSystem(WithContext(bg, acme)), true, uuid.UUID(acme), nil},
		"system only":              {WithSystem(bg), true, uuid.UUID(DefaultID), nil},
		"none, cell":               {bg, true, uuid.UUID{}, ErrNoOrg},
		"none, single tenant":      {bg, false, uuid.UUID(DefaultID), nil},
	} {
		got, err := InsertUUID(c.ctx, c.cell)
		if got != c.want || err != c.err {
			t.Errorf("%s: got %v, %v", name, got, err)
		}
	}
}
