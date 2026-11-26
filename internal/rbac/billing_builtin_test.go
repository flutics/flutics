package rbac

import "testing"

func TestBuiltinAdminExcludesBillingManage(t *testing.T) {
	for _, r := range Builtin {
		if r.Name != "Admin" {
			continue
		}
		s := Set{}
		for _, p := range r.Perms {
			s[p] = true
		}
		if s[BillingManage] {
			t.Fatal("Admin builtin must not include billing:manage")
		}
		if !s[BillingView] {
			t.Fatal("Admin builtin must include billing:view")
		}
		return
	}
	t.Fatal("Admin role missing from Builtin")
}

func TestBuiltinOwnerIncludesBillingManage(t *testing.T) {
	for _, r := range Builtin {
		if r.Name != "Owner" {
			continue
		}
		s := Set{}
		for _, p := range r.Perms {
			s[p] = true
		}
		if !s[BillingManage] || !s[BillingView] {
			t.Fatalf("Owner billing perms: manage=%v view=%v", s[BillingManage], s[BillingView])
		}
		return
	}
	t.Fatal("Owner role missing from Builtin")
}
