package core

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"strings"
)

const (
	allowWebhook = "webhook"
	allowEgress  = "egress"
	// ponytail: 64 entries per scope, scanned linearly per request. A radix
	// index is the upgrade path if a workspace outgrows that.
	maxAllowlistEntries = 64
	maxAllowPatternLen  = 256
)

// AllowEntry is one normalized allowlist pattern.
type AllowEntry struct {
	Scheme   string // empty matches http and https
	Wildcard bool   // *.host
	Host     string // lowercase hostname or IP, no brackets
	Port     string // empty matches any port
	Path     string // prefix; empty matches any path
}

// AllowItem is one row shown in Settings.
type AllowItem struct {
	Pattern string `json:"pattern"`
	Source  string `json:"source"`
}

// AllowlistKind is the four sources for one list.
type AllowlistKind struct {
	Env       []AllowItem `json:"env"`
	Instance  []AllowItem `json:"instance"`
	Org       []AllowItem `json:"org"`
	Workspace []AllowItem `json:"workspace"`
}

// AllowlistPage is the Settings payload for one workspace.
type AllowlistPage struct {
	OrgSlug string        `json:"org_slug"`
	OrgName string        `json:"org_name"`
	Webhook AllowlistKind `json:"webhook"`
	Egress  AllowlistKind `json:"egress"`
}

// ParseAllowPattern checks a host, optional scheme, port, path prefix, or
// wildcard subdomain (*.example.com).
func ParseAllowPattern(raw string) (AllowEntry, error) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > maxAllowPatternLen || strings.ContainsAny(s, " \t\r\n\\?#") {
		return AllowEntry{}, errf(400, "invalid allowlist entry %q", raw)
	}
	e := AllowEntry{}
	rest := s
	if i := strings.Index(rest, "://"); i >= 0 {
		e.Scheme = strings.ToLower(rest[:i])
		if e.Scheme != "https" && e.Scheme != "http" {
			return AllowEntry{}, errf(400, "invalid allowlist entry %q", raw)
		}
		rest = rest[i+3:]
		if rest == "" || strings.Contains(rest, "://") {
			return AllowEntry{}, errf(400, "invalid allowlist entry %q", raw)
		}
	}
	if strings.Contains(rest, "@") {
		return AllowEntry{}, errf(400, "invalid allowlist entry %q", raw)
	}
	if i := strings.Index(rest, "/"); i >= 0 {
		e.Path = rest[i:]
		rest = rest[:i]
		if strings.Contains(e.Path, "..") || strings.Contains(e.Path, "//") {
			return AllowEntry{}, errf(400, "invalid allowlist entry %q", raw)
		}
	}
	host, port, err := splitAllowHost(rest)
	if err != nil {
		return AllowEntry{}, errf(400, "invalid allowlist entry %q", raw)
	}
	if port != "" {
		p, perr := parsePort(port)
		if perr != nil {
			return AllowEntry{}, errf(400, "invalid allowlist entry %q", raw)
		}
		e.Port = p
	}
	if strings.HasPrefix(host, "*.") {
		suffix := strings.ToLower(host[2:])
		if net.ParseIP(suffix) != nil || !validHostname(suffix) || !strings.Contains(suffix, ".") || publicSuffix(suffix) {
			return AllowEntry{}, errf(400, "invalid allowlist entry %q", raw)
		}
		e.Wildcard = true
		e.Host = suffix
	} else if ip := net.ParseIP(host); ip != nil {
		e.Host = canonicalIP(ip).String()
	} else {
		e.Host = strings.TrimSuffix(strings.ToLower(host), ".")
		if !validHostname(e.Host) {
			return AllowEntry{}, errf(400, "invalid allowlist entry %q", raw)
		}
	}
	return e, nil
}

func parsePort(port string) (string, error) {
	n := 0
	if port == "" || len(port) > 5 {
		return "", errf(400, "bad port")
	}
	for _, c := range port {
		if c < '0' || c > '9' {
			return "", errf(400, "bad port")
		}
		n = n*10 + int(c-'0')
	}
	if n < 1 || n > 65535 {
		return "", errf(400, "bad port")
	}
	return port, nil
}

func splitAllowHost(hp string) (host, port string, err error) {
	if hp == "" {
		return "", "", errf(400, "missing host")
	}
	if strings.HasPrefix(hp, "[") {
		end := strings.Index(hp, "]")
		if end <= 1 {
			return "", "", errf(400, "bad host")
		}
		host = hp[1:end]
		rest := hp[end+1:]
		if rest == "" {
			return host, "", nil
		}
		if !strings.HasPrefix(rest, ":") || strings.Contains(rest[1:], ":") {
			return "", "", errf(400, "bad host")
		}
		return host, rest[1:], nil
	}
	if ip := net.ParseIP(hp); ip != nil {
		return ip.String(), "", nil
	}
	if strings.Count(hp, ":") > 1 {
		return "", "", errf(400, "bad host")
	}
	if i := strings.LastIndex(hp, ":"); i >= 0 {
		if hp[i+1:] == "" {
			return "", "", errf(400, "bad host")
		}
		return hp[:i], hp[i+1:], nil
	}
	return hp, "", nil
}

func validHostname(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	labels := strings.Split(h, ".")
	for _, l := range labels {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for _, c := range l {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	return true
}

// String is the canonical pattern stored and shown in Settings.
func (e AllowEntry) String() string {
	var b strings.Builder
	if e.Scheme != "" {
		b.WriteString(e.Scheme)
		b.WriteString("://")
	}
	if e.Wildcard {
		b.WriteString("*.")
	}
	if strings.Contains(e.Host, ":") {
		b.WriteByte('[')
		b.WriteString(e.Host)
		b.WriteByte(']')
	} else {
		b.WriteString(e.Host)
	}
	if e.Port != "" {
		b.WriteByte(':')
		b.WriteString(e.Port)
	}
	b.WriteString(e.Path)
	return b.String()
}

// Match reports whether u is covered by the pattern.
func (e AllowEntry) Match(u *url.URL) bool {
	if u == nil || u.User != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	if e.Scheme != "" && e.Scheme != u.Scheme {
		return false
	}
	if e.Port != "" && urlPort(u) != e.Port {
		return false
	}
	if !e.hostOK(u.Hostname()) {
		return false
	}
	return e.pathOK(u.Path)
}

func (e AllowEntry) hostOK(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if e.Wildcard {
		return host != e.Host && strings.HasSuffix(host, "."+e.Host)
	}
	if ip := net.ParseIP(host); ip != nil && net.ParseIP(e.Host) != nil {
		return canonicalIP(ip).Equal(canonicalIP(net.ParseIP(e.Host)))
	}
	return host == e.Host
}

func (e AllowEntry) pathOK(p string) bool {
	if e.Path == "" {
		return true
	}
	if p == "" {
		p = "/"
	}
	if p == e.Path {
		return true
	}
	prefix := e.Path
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	return strings.HasPrefix(p, prefix)
}

func urlPort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "https" {
		return "443"
	}
	if u.Scheme == "http" {
		return "80"
	}
	return ""
}

func allowMatch(patterns []string, u *url.URL) bool {
	for _, p := range patterns {
		e, err := ParseAllowPattern(p)
		if err != nil {
			if strings.EqualFold(strings.TrimSpace(p), u.Hostname()) {
				return true
			}
			continue
		}
		if e.Match(u) {
			return true
		}
	}
	return false
}

func normalizeAllowPatterns(in []string) ([]string, error) {
	if len(in) > maxAllowlistEntries {
		return nil, errf(400, "at most %d allowlist entries", maxAllowlistEntries)
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		e, err := ParseAllowPattern(raw)
		if err != nil {
			return nil, err
		}
		s := e.String()
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out, nil
}

func (s *Service) envAllowPatterns(kind string) []string {
	if kind == allowEgress {
		return append([]string{}, s.Cfg.EgressAllow...)
	}
	return append([]string{}, s.Cfg.WebhookAllow...)
}

// dialPermitPatterns is the env and instance webhook and egress entries.
// Only these may exempt a blocked IP. Workspace and org rows never do.
func (s *Service) dialPermitPatterns(ctx context.Context) ([]string, error) {
	out := append(append([]string{}, s.Cfg.WebhookAllow...), s.Cfg.EgressAllow...)
	rows, err := s.DB.Query(ctx, `select pattern from flutics.allowlist_entries
		where scope = 'instance' and kind in ('webhook', 'egress') order by pattern`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// effectiveAllowPatterns is env ∪ instance ∪ org ∪ workspace for webhook.
// Egress is env ∪ instance only, so a workspace or org list cannot widen it.
func (s *Service) effectiveAllowPatterns(ctx context.Context, wsID, kind string) ([]string, error) {
	out := s.envAllowPatterns(kind)
	q := `select pattern from flutics.allowlist_entries where kind = $1 and scope = 'instance' order by pattern`
	args := []any{kind}
	if wsID != "" && kind != allowEgress {
		q = `select pattern from flutics.allowlist_entries
			where kind = $1 and (
				scope = 'instance'
				or (scope = 'org' and org_id = (select org_id from flutics.workspaces where id = $2))
				or (scope = 'workspace' and workspace_id = $2)
			) order by pattern`
		args = append(args, wsID)
	}
	rows, err := s.DB.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// effectiveOutboundEgressPatterns is env ∪ instance ∪ workspace egress patterns for outbound HTTPS/SMTP.
func (s *Service) effectiveOutboundEgressPatterns(ctx context.Context, wsID string) ([]string, error) {
	out := s.envAllowPatterns(allowEgress)
	q := `select pattern from flutics.allowlist_entries where kind = $1 and scope = 'instance' order by pattern`
	args := []any{allowEgress}
	if wsID != "" {
		q = `select pattern from flutics.allowlist_entries
			where kind = $1 and (scope = 'instance' or (scope = 'workspace' and workspace_id = $2))
			order by pattern`
		args = append(args, wsID)
	}
	rows, err := s.DB.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Service) AllowlistPage(ctx context.Context, wsID string) (*AllowlistPage, error) {
	page := &AllowlistPage{}
	if err := s.DB.QueryRow(ctx, `select o.slug, o.name from flutics.orgs o
		join flutics.workspaces w on w.org_id = o.id where w.id = $1`, wsID).Scan(&page.OrgSlug, &page.OrgName); err != nil {
		return nil, err
	}
	var err error
	if page.Webhook, err = s.allowlistKind(ctx, wsID, allowWebhook); err != nil {
		return nil, err
	}
	if page.Egress, err = s.allowlistKind(ctx, wsID, allowEgress); err != nil {
		return nil, err
	}
	return page, nil
}

func (s *Service) allowlistKind(ctx context.Context, wsID, kind string) (AllowlistKind, error) {
	k := AllowlistKind{
		Env:       itemsFrom(s.envAllowPatterns(kind), "env"),
		Instance:  []AllowItem{},
		Org:       []AllowItem{},
		Workspace: []AllowItem{},
	}
	q := `select scope, pattern from flutics.allowlist_entries
		where kind = $1 and (
			scope = 'instance'
			or (scope = 'org' and org_id = (select org_id from flutics.workspaces where id = $2))
			or (scope = 'workspace' and workspace_id = $2)
		) order by pattern`
	args := []any{kind, wsID}
	if kind == allowEgress {
		q = `select scope, pattern from flutics.allowlist_entries
			where kind = $1 and scope = 'instance' order by pattern`
		args = []any{kind}
	}
	rows, err := s.DB.Query(ctx, q, args...)
	if err != nil {
		return k, err
	}
	defer rows.Close()
	for rows.Next() {
		var scope, pattern string
		if err := rows.Scan(&scope, &pattern); err != nil {
			return k, err
		}
		item := AllowItem{Pattern: pattern, Source: scope}
		switch scope {
		case "instance":
			k.Instance = append(k.Instance, item)
		case "org":
			k.Org = append(k.Org, item)
		case "workspace":
			k.Workspace = append(k.Workspace, item)
		}
	}
	return k, rows.Err()
}

func itemsFrom(patterns []string, source string) []AllowItem {
	out := make([]AllowItem, 0, len(patterns))
	for _, p := range patterns {
		out = append(out, AllowItem{Pattern: p, Source: source})
	}
	return out
}

// ReplaceAllowlist replaces one scope of a kind. orgID is set for org scope,
// wsID for workspace scope. Instance and org edits are audited without a
// workspace (instance audit log); workspace edits are audited on that workspace.
func (s *Service) ReplaceAllowlist(ctx context.Context, kind, scope, orgID, wsID, actorID string, entries []string) error {
	if kind != allowWebhook && kind != allowEgress {
		return ErrNotFound
	}
	switch scope {
	case "instance":
		if orgID != "" || wsID != "" {
			return errf(400, "instance allowlist has no org or workspace")
		}
	case "org":
		if orgID == "" || wsID != "" {
			return errf(400, "org allowlist needs an organization")
		}
	case "workspace":
		if wsID == "" || orgID != "" {
			return errf(400, "workspace allowlist needs a workspace")
		}
	default:
		return errf(400, "scope must be instance, org, or workspace")
	}
	if kind == allowEgress && scope != "instance" {
		return errf(400, "egress allowlist is instance scope only")
	}
	patterns, err := normalizeAllowPatterns(entries)
	if err != nil {
		return err
	}
	if scope != "instance" {
		for _, p := range patterns {
			e, err := ParseAllowPattern(p)
			if err != nil {
				return err
			}
			if privilegedAllowHost(e) {
				return errf(400, "private addresses and localhost can only be allowlisted at instance scope")
			}
		}
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	where, args := allowlistWhere(kind, scope, orgID, wsID)
	var before []string
	rows, err := tx.Query(ctx, `select pattern from flutics.allowlist_entries `+where+` order by pattern`, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			rows.Close()
			return err
		}
		before = append(before, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if before == nil {
		before = []string{}
	}
	if _, err := tx.Exec(ctx, `delete from flutics.allowlist_entries `+where, args...); err != nil {
		return err
	}
	for _, p := range patterns {
		var org, ws, by any
		if orgID != "" {
			org = orgID
		} else if scope == "instance" {
			var oid string
			if err := tx.QueryRow(ctx, `select id from flutics.orgs order by created_at limit 1`).Scan(&oid); err != nil {
				return err
			}
			org = oid
		}
		if wsID != "" {
			ws = wsID
			if org == nil {
				var oid string
				if err := tx.QueryRow(ctx, `select org_id from flutics.workspaces where id = $1`, wsID).Scan(&oid); err != nil {
					return err
				}
				org = oid
			}
		}
		if actorID != "" {
			by = actorID
		}
		if _, err := tx.Exec(ctx, `insert into flutics.allowlist_entries(kind, scope, org_id, workspace_id, pattern, created_by)
			values ($1,$2,$3,$4,$5,$6)`, kind, scope, org, ws, p, by); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	auditWS := ""
	if scope == "workspace" {
		auditWS = wsID
	}
	meta := map[string]any{"scope": scope, "kind": kind, "before": before, "after": patterns}
	if orgID != "" {
		meta["org_id"] = orgID
	}
	s.Audit(ctx, auditWS, actorID, "", "allowlist.update", kind, meta)
	return nil
}

func allowlistWhere(kind, scope, orgID, wsID string) (string, []any) {
	switch scope {
	case "instance":
		return `where kind = $1 and scope = 'instance'`, []any{kind}
	case "org":
		return `where kind = $1 and scope = 'org' and org_id = $2`, []any{kind, orgID}
	default:
		return `where kind = $1 and scope = 'workspace' and workspace_id = $2`, []any{kind, wsID}
	}
}

// OrgIDBySlug resolves an organization slug.
func (s *Service) OrgIDBySlug(ctx context.Context, slug string) (string, error) {
	var id string
	err := s.DB.QueryRow(ctx, `select id from flutics.orgs where slug = $1`, strings.TrimSpace(slug)).Scan(&id)
	if noRows(err) {
		return "", ErrNotFound
	}
	return id, err
}

func canonicalIP(ip net.IP) net.IP {
	if ip == nil {
		return nil
	}
	if v4 := ip.To4(); v4 != nil {
		return v4
	}
	return ip
}

var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), // CGNAT
	netip.MustParsePrefix("0.0.0.0/8"),     // this network
	netip.MustParsePrefix("192.0.0.0/24"),  // IETF protocol assignments
	netip.MustParsePrefix("198.18.0.0/15"), // benchmarking
}

func isBlockedIP(ip net.IP) bool {
	ip = canonicalIP(ip)
	if ip == nil {
		return true
	}
	if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	a, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	a = a.Unmap()
	for _, p := range blockedPrefixes {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// privilegedAllowHost is an address only env and instance lists may name.
func privilegedAllowHost(e AllowEntry) bool {
	if e.Host == "localhost" {
		return true
	}
	ip := net.ParseIP(e.Host)
	return ip != nil && isBlockedIP(ip)
}

// publicSuffix is a small set of multi-label registry suffixes. A wildcard
// of the suffix itself (*.co.uk) would match every name under that registry.
func publicSuffix(host string) bool {
	switch host {
	case "co.uk", "org.uk", "ac.uk", "gov.uk", "me.uk", "net.uk",
		"com.au", "net.au", "org.au", "edu.au",
		"co.nz", "org.nz", "net.nz",
		"co.jp", "or.jp", "ne.jp", "ac.jp",
		"co.za", "co.in", "co.kr", "co.id",
		"com.br", "com.mx", "com.ar", "com.tr",
		"com.sg", "com.hk", "com.tw", "com.cn",
		"com.pl", "com.pt":
		return true
	default:
		return false
	}
}

// ipExplicitlyAllowed is true when the IP itself (or localhost, for loopback)
// is an env or instance allowlist entry. patterns must be dialPermitPatterns;
// a hostname that merely resolves there is not enough.
func ipExplicitlyAllowed(patterns []string, ip net.IP) bool {
	ip = canonicalIP(ip)
	if ip == nil {
		return false
	}
	for _, p := range patterns {
		e, err := ParseAllowPattern(p)
		if err != nil || e.Wildcard {
			continue
		}
		if hip := net.ParseIP(e.Host); hip != nil && canonicalIP(hip).Equal(ip) {
			return true
		}
		if e.Host == "localhost" && ip.IsLoopback() {
			return true
		}
	}
	return false
}

// chooseDialIP picks a connectable address. Blocked addresses are skipped
// unless patterns (env and instance entries only) name that IP or localhost.
func chooseDialIP(ips []net.IP, patterns []string) (net.IP, error) {
	for _, ip := range ips {
		c := canonicalIP(ip)
		if c == nil {
			continue
		}
		if isBlockedIP(c) && !ipExplicitlyAllowed(patterns, c) {
			continue
		}
		return c, nil
	}
	return nil, errf(403, "webhook host resolves to a blocked address")
}
