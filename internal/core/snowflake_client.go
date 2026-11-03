package core

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/meadow-platform/meadow/internal/snowflake"
	"github.com/meadow-platform/meadow/internal/version"
)

func (s *Service) snowflakeBaseURL(account string) string {
	if s.SnowflakeBaseURL != nil {
		return s.SnowflakeBaseURL(account)
	}
	// Hostnames use hyphens: myorg-my_acct is reached at myorg-my-acct.
	// The stored identifier (used in key-pair JWTs) keeps its underscores.
	return "https://" + strings.ToLower(strings.ReplaceAll(account, "_", "-")) + ".snowflakecomputing.com"
}

func (s *Service) snowflakeHTTPClient(ctx context.Context, wsID string) *http.Client {
	eg, err := s.effectiveOutboundEgressPatterns(ctx, wsID)
	if err != nil {
		eg = nil
	}
	dialPatterns, _ := s.dialPermitPatterns(ctx)
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			if len(eg) > 0 {
				u := &url.URL{Scheme: "https", Host: net.JoinHostPort(host, port)}
				if !allowMatch(eg, u) {
					return nil, errf(403, "snowflake host %s is not in the egress allowlist", host)
				}
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			addrs := make([]net.IP, len(ips))
			for i, ia := range ips {
				addrs[i] = ia.IP
			}
			ip, err := chooseDialIP(addrs, dialPatterns)
			if err != nil {
				return nil, err
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		},
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 120 * time.Second,
	}
	return &http.Client{Timeout: 120 * time.Second, Transport: transport}
}

type sfConnLimiter struct {
	mu sync.Mutex
	m  map[string]*sfSem
}

type sfSem struct {
	ch  chan struct{}
	max int
}

func (s *Service) snowflakeLimiter() *sfConnLimiter {
	return s.sfLim
}

func (l *sfConnLimiter) acquire(ctx context.Context, connID string, max int) (*sfSem, error) {
	if max <= 0 {
		max = 8
	}
	l.mu.Lock()
	if l.m == nil {
		l.m = make(map[string]*sfSem)
	}
	sem, ok := l.m[connID]
	if !ok || sem.max != max {
		sem = &sfSem{ch: make(chan struct{}, max), max: max}
		l.m[connID] = sem
	}
	l.mu.Unlock()
	wait := 2 * time.Second
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case sem.ch <- struct{}{}:
		return sem, nil
	case <-timer.C:
		return nil, codedErr(429, "snowflake_busy", "Snowflake connection is at capacity")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (l *sfConnLimiter) release(sem *sfSem) {
	if sem == nil {
		return
	}
	select {
	case <-sem.ch:
	default:
	}
}

func (s *Service) snowflakeExecutor(wsID string) snowflake.Executor {
	if s.sfExec != nil {
		return s.sfExec
	}
	ua := "Meadow/" + version.Version
	return &snowflake.Client{
		HTTP:             s.snowflakeHTTPClient(context.Background(), wsID),
		BaseURL:          func(account string) string { return s.snowflakeBaseURL(account) },
		UserAgent:        ua,
		MaxResponseBytes: snowflake.DefaultMaxResponseBytes,
	}
}

func (s *Service) snowflakeOAuthClient(wsID string) *snowflake.OAuthClient {
	return &snowflake.OAuthClient{
		HTTP:             s.snowflakeHTTPClient(context.Background(), wsID),
		BaseURL:          func(account string) string { return s.snowflakeBaseURL(account) },
		MaxResponseBytes: snowflake.DefaultMaxResponseBytes,
	}
}
