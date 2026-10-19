package config

// ResolveRateLimitBackend maps auto/memory/postgres/redis to the backend in use.
func ResolveRateLimitBackend(cfg Config) string {
	kind := cfg.RateLimitBackend
	if kind == "" || kind == "auto" {
		if cfg.RedisURL != "" {
			return "redis"
		}
		if IsProduction(cfg.Env) {
			return "postgres"
		}
		return "memory"
	}
	return kind
}
