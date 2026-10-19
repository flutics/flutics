// Package seed creates the local development data set: the Acme organization,
// workspaces, users, groups, the example apps (including the Roadmap board
// seeded from plans/) and a dataset.
package seed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/meadow-platform/meadow/internal/bundler"
	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/rbac"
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

// seededApps are published into Acme Sales, in this order.
var seededApps = []string{"fx-rates", "sales-crm", "revenue-report", "ops-tickets", "roadmap", "transaction-lab", "homework-teacher", "homework"}

// Run seeds the database if the Acme org does not exist yet. When the org
// exists but the demo rows are missing (an earlier seed stopped after
// publishing the apps), it adds the rows only.
func Run(ctx context.Context, s *core.Service, examplesDir, password string) error {
	var exists bool
	if err := s.DB.QueryRow(ctx, `select exists(select 1 from meadow.orgs where slug = 'acme')`).Scan(&exists); err != nil {
		return err
	}
	if exists {
		if err := ensureMissingSeedApps(ctx, s, examplesDir); err != nil {
			return err
		}
		return resumeRows(ctx, s)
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
	for _, slug := range seededApps {
		if err := PublishDir(ctx, s, filepath.Join(examplesDir, slug), sales.ID, ids["admin"], perms, "seed"); err != nil {
			return fmt.Errorf("seed app %s: %w", slug, err)
		}
	}
	if err := SeedHomeworkDemo(ctx, s, sales.ID, ids["admin"]); err != nil {
		return fmt.Errorf("seed homework demo: %w", err)
	}
	return seedRowsAndPrefs(ctx, s, sales.ID, ids)
}

func seedRowsAndPrefs(ctx context.Context, s *core.Service, salesID string, ids map[string]string) error {
	if err := seedRows(ctx, s, salesID, ids); err != nil {
		return fmt.Errorf("seed rows: %w", err)
	}
	s.PutPrefs(ctx, ids["admin"], "light", &salesID)
	s.PutTabs(ctx, ids["admin"], salesID, []string{"sales-crm", "revenue-report", "ops-tickets", "roadmap"})
	s.PutSidebar(ctx, ids["admin"], salesID, []core.SidebarItem{{Type: "page", Ref: "home"}, {Type: "page", Ref: "catalog"}, {Type: "page", Ref: "connections"},
		{Type: "app", Ref: "sales-crm"}, {Type: "app", Ref: "revenue-report"}})
	return nil
}

// seededTables hold the demo rows; seedRows fills them in one transaction.
var seededTables = []struct{ app, table string }{
	{"sales-crm", "companies"}, {"sales-crm", "deals"}, {"revenue-report", "bookings"},
	{"ops-tickets", "tickets"}, {"roadmap", "issues"}, {"fx-rates", "rates"},
}

// ensureMissingSeedApps publishes any seeded example app that is not on the
// server yet (e.g. after adding a new demo app to seededApps on an existing
// Acme database such as the public Render demo).
func ensureMissingSeedApps(ctx context.Context, s *core.Service, examplesDir string) error {
	var salesID string
	if err := s.DB.QueryRow(ctx, `select w.id from meadow.workspaces w join meadow.orgs o on o.id = w.org_id where o.slug = 'acme' and w.slug = 'acme-sales'`).Scan(&salesID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	var adminID string
	if err := s.DB.QueryRow(ctx, `select id from meadow.users where email = $1`, AdminEmail).Scan(&adminID); err != nil {
		return fmt.Errorf("seed ensure apps: admin user: %w", err)
	}
	perms, err := rbac.Effective(ctx, s.DB, adminID, salesID)
	if err != nil {
		return err
	}
	for _, slug := range seededApps {
		if schemaOf(ctx, s, slug) != `""` {
			continue
		}
		dir := filepath.Join(examplesDir, slug)
		if err := PublishDir(ctx, s, dir, salesID, adminID, perms, "seed"); err != nil {
			return fmt.Errorf("seed app %s: %w", slug, err)
		}
	}
	return SeedHomeworkDemo(ctx, s, salesID, adminID)
}

// resumeRows completes a seed that stopped after the apps were published: if
// every seeded app exists and all of its seeded tables are empty, the rows are
// added. Any other partial state is reported rather than guessed at.
func resumeRows(ctx context.Context, s *core.Service) error {
	for _, slug := range seededApps {
		if schemaOf(ctx, s, slug) == `""` {
			return fmt.Errorf("seed incomplete: the acme org exists but app %s is missing; reset the database (or unset MEADOW_SEED) to continue", slug)
		}
	}
	for _, t := range seededTables {
		var has bool
		if err := s.DB.QueryRow(ctx, `select exists(select 1 from `+schemaOf(ctx, s, t.app)+`.`+t.table+`)`).Scan(&has); err != nil {
			return err
		}
		if has {
			return nil // seeded (or the demo data is in use): leave it alone
		}
	}
	var salesID string
	if err := s.DB.QueryRow(ctx, `select w.id from meadow.workspaces w join meadow.orgs o on o.id = w.org_id where o.slug = 'acme' and w.slug = 'acme-sales'`).Scan(&salesID); err != nil {
		return fmt.Errorf("seed resume: workspace acme-sales: %w", err)
	}
	ids := map[string]string{}
	for _, p := range people {
		var id string
		if err := s.DB.QueryRow(ctx, `select id from meadow.users where email = $1`, p.email).Scan(&id); err != nil {
			return fmt.Errorf("seed resume: user %s: %w", p.email, err)
		}
		ids[p.key] = id
	}
	return seedRowsAndPrefs(ctx, s, salesID, ids)
}

// rowWriter writes demo rows in one transaction with the same request claims
// the app runtime sets (meadow.user_id, meadow.user_email, meadow.groups) for
// the user each row is attributed to. App tables use FORCE ROW LEVEL SECURITY,
// so their insert policies apply to the table owner too; only a superuser or a
// BYPASSRLS role skips them, and managed Postgres (Render, RDS, Cloud SQL)
// gives neither. Seeding as the attributed user keeps the demo data valid
// under the apps' own policies.
type rowWriter struct {
	ctx context.Context
	s   *core.Service
	tx  pgx.Tx
	ws  string
	ids map[string]string
	cur string
}

// as switches the claims to the seeded user key (admin, sam, ...).
func (w *rowWriter) as(key string) error {
	uid := w.ids[key]
	if uid == "" {
		return fmt.Errorf("unknown seed user %q", key)
	}
	if uid == w.cur {
		return nil
	}
	id, err := w.s.LoadIdentity(w.ctx, uid, w.ws)
	if err != nil {
		return err
	}
	groups, _ := json.Marshal(id.Groups)
	if _, err := w.tx.Exec(w.ctx, `select set_config('meadow.user_id', $1, true), set_config('meadow.user_email', $2, true), set_config('meadow.groups', $3, true)`,
		id.UserID, id.Email, string(groups)); err != nil {
		return err
	}
	w.cur = uid
	return nil
}

// exec runs one insert as the given seeded user.
func (w *rowWriter) exec(key, sql string, args ...any) error {
	if err := w.as(key); err != nil {
		return err
	}
	_, err := w.tx.Exec(w.ctx, sql, args...)
	return err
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

func seedRows(ctx context.Context, s *core.Service, salesID string, ids map[string]string) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	w := &rowWriter{ctx: ctx, s: s, tx: tx, ws: salesID, ids: ids}
	crm := schemaOf(ctx, s, "sales-crm")
	companies := []struct{ name, domain, seg string }{
		{"Northwind Traders", "northwind.example", "enterprise"}, {"Globex", "globex.example", "mid_market"}, {"Initech", "initech.example", "enterprise"},
		{"Umbrella Labs", "umbrella.example", "smb"}, {"Stark Logistics", "stark.example", "enterprise"}, {"Hooli", "hooli.example", "mid_market"},
		{"Vandelay Imports", "vandelay.example", "smb"},
	}
	cid := map[string]string{}
	for _, c := range companies {
		var id string
		if err := w.as("sam"); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `insert into `+crm+`.companies(name, domain, segment, owner_id, created_by) values ($1,$2,$3,$4,$4) returning id`,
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
		if err := w.exec(d.owner, `insert into `+crm+`.deals(company_id, title, stage, amount, close_date, owner_id, created_by, created_at, updated_at)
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
				if err := w.exec("jordan", `insert into `+rev+`.bookings(booked_at, region, amount_usd, customer, created_by) values ($1,$2,$3,$4,$5)`,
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
		if err := w.exec(t.requester, `insert into `+ops+`.tickets(title, priority, status, assignee_id, requester_id, company, created_by, created_at, updated_at)
			values ($1,$2,$3,$4,$5,$6,$5,$7,$7)`, t.title, t.prio, t.status, asg, ids[t.requester], comp, ts); err != nil {
			return err
		}
	}
	if err := seedRoadmap(ctx, w, now); err != nil {
		return err
	}
	fx := schemaOf(ctx, s, "fx-rates")
	for _, c := range []struct {
		cur  string
		rate float64
	}{{"EUR", 1.09}, {"GBP", 1.27}, {"HUF", 0.0027}, {"JPY", 0.0067}, {"BRL", 0.18}} {
		if err := w.exec("admin", `insert into `+fx+`.rates(currency, rate_to_usd, as_of) values ($1,$2,$3)`, c.cur, c.rate, now.Format("2006-01-02")); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
