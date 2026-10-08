// Package seed creates the local development data set: the Acme organization,
// workspaces, users, groups, the example apps (including the Roadmap board
// seeded from plans/) and a dataset.
package seed

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"time"

	"github.com/allanbr/meadow/internal/bundler"
	"github.com/allanbr/meadow/internal/core"
	"github.com/allanbr/meadow/internal/rbac"
)

// AdminEmail is the seeded development administrator.
const AdminEmail = "admin@acme.test"

type person struct{ key, email, name string }

var people = []person{
	{"admin", AdminEmail, "Robin Hayes"},
	{"sam", "sam@acme.test", "Sam Rivera"},
	{"taylor", "taylor@acme.test", "Taylor Morgan"},
	{"alex", "alex@acme.test", "Alex Kim"},
	{"jordan", "jordan@acme.test", "Jordan Lee"},
	{"casey", "casey@acme.test", "Casey Patel"},
	{"riley", "riley@acme.test", "Riley Chen"},
}

// Run seeds the database if the Acme org does not exist yet.
func Run(ctx context.Context, s *core.Service, examplesDir, password string) error {
	var exists bool
	s.DB.QueryRow(ctx, `select exists(select 1 from meadow.orgs where slug = 'acme')`).Scan(&exists)
	if exists {
		return nil
	}
	if err := rbac.EnsureBuiltins(ctx, s.DB); err != nil {
		return err
	}
	var orgID string
	if err := s.DB.QueryRow(ctx, `insert into meadow.orgs(slug, name) values ('acme', 'Acme') returning id`).Scan(&orgID); err != nil {
		return err
	}
	ids := map[string]string{}
	for _, p := range people {
		u, err := s.CreateUser(ctx, orgID, p.email, p.name, password, "local", nil)
		if err != nil {
			return fmt.Errorf("seed user %s: %w", p.email, err)
		}
		ids[p.key] = u.ID
	}
	s.DB.Exec(ctx, `update meadow.users set source = 'scim', external_id = 'entra-' || left(id::text, 8) where email in ('sam@acme.test','taylor@acme.test','alex@acme.test','jordan@acme.test','casey@acme.test')`)

	sales, err := s.CreateWorkspace(ctx, orgID, "Acme Sales", "acme-sales", ids["admin"])
	if err != nil {
		return err
	}
	finance, err := s.CreateWorkspace(ctx, orgID, "Acme Finance", "acme-finance", ids["admin"])
	if err != nil {
		return err
	}
	ops, err := s.CreateWorkspace(ctx, orgID, "Acme Ops", "acme-ops", ids["admin"])
	if err != nil {
		return err
	}
	type grp struct {
		name, role, source string
		members            []string
	}
	salesGroups := []grp{
		{"Platform Admins", "Owner", "local", []string{"admin"}},
		{"IT", "Admin", "scim", []string{"alex"}},
		{"Sales Ops", "Builder", "scim", []string{"sam", "admin"}},
		{"Finance Analytics", "Builder", "scim", []string{"jordan", "admin"}},
		{"Sales", "Member", "scim", []string{"taylor", "sam"}},
		{"Operations", "Member", "scim", []string{"casey"}},
		{"Contractors", "Viewer", "local", []string{"riley"}},
	}
	mk := func(wsID string, groups []grp) error {
		for _, g := range groups {
			var ext *string
			if g.source == "scim" {
				e := "entra-" + core.Slugify(g.name)
				ext = &e
			}
			gr, err := s.CreateGroup(ctx, wsID, g.name, "", g.source, ext)
			if err != nil {
				return err
			}
			mem := []string{}
			for _, m := range g.members {
				mem = append(mem, ids[m])
			}
			if err := s.SetGroupMembers(ctx, wsID, gr.ID, mem); err != nil {
				return err
			}
			if err := s.SetSubjectRoles(ctx, wsID, "group", gr.ID, []string{s.BuiltinRoleID(ctx, g.role)}); err != nil {
				return err
			}
		}
		return nil
	}
	if err := mk(sales.ID, salesGroups); err != nil {
		return err
	}
	if err := mk(finance.ID, []grp{{"Platform Admins", "Owner", "local", []string{"admin"}}, {"Finance Analytics", "Builder", "scim", []string{"jordan"}}, {"Finance", "Member", "scim", []string{"taylor"}}}); err != nil {
		return err
	}
	if err := mk(ops.ID, []grp{{"Platform Admins", "Owner", "local", []string{"admin"}}, {"Operations", "Member", "scim", []string{"casey", "alex"}}}); err != nil {
		return err
	}

	perms, _ := rbac.Effective(ctx, s.DB, ids["admin"], sales.ID)
	for _, slug := range []string{"fx-rates", "sales-crm", "revenue-report", "ops-tickets", "roadmap"} {
		if err := PublishDir(ctx, s, filepath.Join(examplesDir, slug), sales.ID, ids["admin"], perms, "seed"); err != nil {
			return fmt.Errorf("seed app %s: %w", slug, err)
		}
	}
	if err := seedRows(ctx, s, ids); err != nil {
		return err
	}
	s.PutPrefs(ctx, ids["admin"], "light", &sales.ID)
	s.PutTabs(ctx, ids["admin"], sales.ID, []string{"sales-crm", "revenue-report", "ops-tickets", "roadmap"})
	s.PutSidebar(ctx, ids["admin"], sales.ID, []core.SidebarItem{{Type: "page", Ref: "home"}, {Type: "page", Ref: "catalog"}, {Type: "page", Ref: "connections"},
		{Type: "app", Ref: "sales-crm"}, {Type: "app", Ref: "revenue-report"}})
	return nil
}

// PublishDir builds (if needed) and publishes an app directory.
func PublishDir(ctx context.Context, s *core.Service, dir, wsID, actorID string, perms rbac.Set, trigger string) error {
	y, err := os.ReadFile(filepath.Join(dir, "meadow.yaml"))
	if err != nil {
		return err
	}
	var bundle []byte
	if _, err := bundler.Entry(dir); err == nil {
		if bundle, err = bundler.Build(dir, true); err != nil {
			return err
		}
	}
	_, err = s.Publish(ctx, core.PublishInput{WorkspaceID: wsID, ManifestYAML: y, Bundle: bundle, ActorID: actorID, Perms: perms, Trigger: trigger})
	if e, ok := core.AsError(err); ok && e.Detail != nil {
		return fmt.Errorf("%s", e.Msg)
	}
	return err
}

func schemaOf(ctx context.Context, s *core.Service, slug string) string {
	var sn string
	s.DB.QueryRow(ctx, `select schema_name from meadow.apps where slug = $1`, slug).Scan(&sn)
	return `"` + sn + `"`
}

func seedRows(ctx context.Context, s *core.Service, ids map[string]string) error {
	crm := schemaOf(ctx, s, "sales-crm")
	companies := []struct{ name, domain, seg string }{
		{"Northwind Traders", "northwind.example", "enterprise"}, {"Globex", "globex.example", "mid_market"}, {"Initech", "initech.example", "enterprise"},
		{"Umbrella Labs", "umbrella.example", "smb"}, {"Stark Logistics", "stark.example", "enterprise"}, {"Hooli", "hooli.example", "mid_market"},
		{"Vandelay Imports", "vandelay.example", "smb"},
	}
	cid := map[string]string{}
	for _, c := range companies {
		var id string
		if err := s.DB.QueryRow(ctx, `insert into `+crm+`.companies(name, domain, segment, owner_id, created_by) values ($1,$2,$3,$4,$4) returning id`,
			c.name, c.domain, c.seg, ids["sam"]).Scan(&id); err != nil {
			return err
		}
		cid[c.name] = id
	}
	now := time.Now()
	deals := []struct {
		title, company, stage string
		amount                float64
		owner                 string
		ago                   time.Duration
		close                 int
	}{
		{"Q1 expansion", "Northwind Traders", "lead", 25000, "admin", 2 * time.Minute, 90},
		{"Annual platform renewal", "Northwind Traders", "proposal", 48000, "sam", 2 * time.Hour, 30},
		{"Analytics add-on", "Globex", "qualified", 12500, "taylor", 5 * time.Hour, 45},
		{"EMEA expansion — 40 seats", "Initech", "won", 86000, "admin", 26 * time.Hour, -3},
		{"Pilot: support workflows", "Umbrella Labs", "lead", 6000, "sam", 30 * time.Hour, 60},
		{"Data residency upgrade", "Stark Logistics", "proposal", 31000, "taylor", 50 * time.Hour, 21},
		{"Self-serve to enterprise", "Hooli", "qualified", 54000, "admin", 74 * time.Hour, 40},
		{"Training package", "Vandelay Imports", "lost", 4200, "sam", 98 * time.Hour, -10},
	}
	for _, d := range deals {
		ts := now.Add(-d.ago)
		if _, err := s.DB.Exec(ctx, `insert into `+crm+`.deals(company_id, title, stage, amount, close_date, owner_id, created_by, created_at, updated_at)
			values ($1,$2,$3,$4,$5,$6,$6,$7,$7)`, cid[d.company], d.title, d.stage, d.amount, now.AddDate(0, 0, d.close).Format("2006-01-02"), ids[d.owner], ts); err != nil {
			return err
		}
	}
	// The touch trigger sets updated_at on update only, so the seeded timestamps stay.
	rev := schemaOf(ctx, s, "revenue-report")
	r := rand.New(rand.NewSource(42))
	regions := []struct {
		name string
		base float64
	}{{"EMEA", 150000}, {"North America", 135000}, {"APAC", 58000}, {"LATAM", 24000}}
	customers := []string{"Northwind Traders", "Globex", "Initech", "Hooli", "Stark Logistics", "Umbrella Labs", "Contoso", "Fabrikam"}
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -11, 0)
	for m := 0; m < 12; m++ {
		month := start.AddDate(0, m, 0)
		growth := 1 + float64(m)*0.025
		for _, rg := range regions {
			n := 3 + r.Intn(3)
			for i := 0; i < n; i++ {
				day := month.AddDate(0, 0, r.Intn(27))
				if day.After(now) {
					day = now
				}
				amt := rg.base * growth / float64(n) * (0.8 + r.Float64()*0.4)
				if _, err := s.DB.Exec(ctx, `insert into `+rev+`.bookings(booked_at, region, amount_usd, customer, created_by) values ($1,$2,$3,$4,$5)`,
					day.Format("2006-01-02"), rg.name, float64(int(amt)), customers[r.Intn(len(customers))], ids["jordan"]); err != nil {
					return err
				}
			}
		}
	}
	ops := schemaOf(ctx, s, "ops-tickets")
	tickets := []struct {
		title, prio, status, assignee, requester, company string
		ago                                               time.Duration
	}{
		{"Laptop refresh for Q4 hires", "P2", "in_progress", "casey", "taylor", "", 48 * time.Hour},
		{"Badge access for new office", "P1", "open", "alex", "sam", "", 4 * time.Hour},
		{"Renew conference room displays", "P3", "open", "", "admin", "", 120 * time.Hour},
		{"VPN profile for contractors", "P2", "waiting", "casey", "riley", "", 24 * time.Hour},
		{"Desk move: Finance team", "P3", "done", "jordan", "jordan", "", 192 * time.Hour},
		{"Sandbox tenant for Globex pilot", "P2", "open", "alex", "sam", "Globex", 6 * time.Hour},
	}
	for _, t := range tickets {
		var asg any
		if t.assignee != "" {
			asg = ids[t.assignee]
		}
		var comp any
		if t.company != "" {
			comp = t.company
		}
		ts := now.Add(-t.ago)
		if _, err := s.DB.Exec(ctx, `insert into `+ops+`.tickets(title, priority, status, assignee_id, requester_id, company, created_by, created_at, updated_at)
			values ($1,$2,$3,$4,$5,$6,$5,$7,$7)`, t.title, t.prio, t.status, asg, ids[t.requester], comp, ts); err != nil {
			return err
		}
	}
	if err := seedRoadmap(ctx, s, ids, now); err != nil {
		return err
	}
	fx := schemaOf(ctx, s, "fx-rates")
	for _, c := range []struct {
		cur  string
		rate float64
	}{{"EUR", 1.09}, {"GBP", 1.27}, {"HUF", 0.0027}, {"JPY", 0.0067}, {"BRL", 0.18}} {
		if _, err := s.DB.Exec(ctx, `insert into `+fx+`.rates(currency, rate_to_usd, as_of) values ($1,$2,$3)`, c.cur, c.rate, now.Format("2006-01-02")); err != nil {
			return err
		}
	}
	return nil
}
