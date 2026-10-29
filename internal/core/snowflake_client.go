package core

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/meadow-platform/meadow/internal/snowflake"
)

func (s *Service) snowflakeBaseURL(account string) string {
	if s.SnowflakeBaseURL != nil {
		return s.SnowflakeBaseURL(account)
	}
	return "https://" + account + ".snowflakecomputing.com"
}

func (s *Service) snowflakeHTTPClient(ctx context.Context, wsID string) *http.Client {
	eg, err := s.effectiveSMTPEgressPatterns(ctx, wsID)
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

func isSnowflakeHost(host string) bool {
	return host == "snowflakecomputing.com" || len(host) > len(".snowflakecomputing.com") &&
		host[len(host)-len(".snowflakecomputing.com"):] == ".snowflakecomputing.com"
}

func (s *Service) snowflakeOAuthClient(wsID string) *snowflake.OAuthClient {
	return &snowflake.OAuthClient{
		HTTP:    s.snowflakeHTTPClient(context.Background(), wsID),
		BaseURL: func(account string) string { return s.snowflakeBaseURL(account) },
	}
}
