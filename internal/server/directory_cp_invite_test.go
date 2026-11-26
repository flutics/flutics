package server

import (
	"errors"
	"testing"

	"github.com/flutics/flutics/internal/core"
)

func TestMapCPInviteErr(t *testing.T) {
	upstream := errors.New("upstream body")
	tests := []struct {
		status int
		err    error
		want   *core.Error
	}{
		{
			status: 401,
			err:    upstream,
			want:   &core.Error{Status: 503, Msg: "control plane admin token rejected; check FLUTICS_CP_ADMIN_TOKEN configuration"},
		},
		{
			status: 403,
			err:    upstream,
			want:   &core.Error{Status: 503, Msg: "control plane admin token rejected; check FLUTICS_CP_ADMIN_TOKEN configuration"},
		},
		{
			status: 404,
			err:    upstream,
			want:   &core.Error{Status: 404, Msg: "organization is not registered on the control plane"},
		},
		{
			status: 502,
			err:    upstream,
			want:   &core.Error{Status: 502, Msg: "control plane did not respond; try again"},
		},
		{
			status: 503,
			err:    upstream,
			want:   &core.Error{Status: 502, Msg: "control plane did not respond; try again"},
		},
		{
			status: 504,
			err:    upstream,
			want:   &core.Error{Status: 502, Msg: "control plane did not respond; try again"},
		},
		{
			status: 0,
			err:    errors.New("FLUTICS_CP_ADMIN_TOKEN not configured"),
			want:   nil, // handled before mapCPInviteErr in addUser
		},
	}
	for _, tc := range tests {
		got := mapCPInviteErr(tc.status, tc.err)
		if tc.want == nil {
			if got != nil {
				t.Fatalf("status %d: want nil, got %+v", tc.status, got)
			}
			continue
		}
		if got == nil {
			t.Fatalf("status %d: got nil", tc.status)
		}
		ce, ok := got.(*core.Error)
		if !ok {
			t.Fatalf("status %d: got %T", tc.status, got)
		}
		if ce.Status != tc.want.Status || ce.Msg != tc.want.Msg {
			t.Fatalf("status %d: got status=%d msg=%q, want status=%d msg=%q",
				tc.status, ce.Status, ce.Msg, tc.want.Status, tc.want.Msg)
		}
	}
}
