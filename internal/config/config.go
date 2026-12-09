package config

import (
	"log"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is the process configuration. Admin credentials are read once to
// bootstrap the first user; after that the database is the source of truth.
type Config struct {
	ListenAddr     string
	DataDir        string
	ClusterName    string
	AdminUsername  string
	AdminPassword  string
	IdleTimeout    time.Duration
	MaxLifetime    time.Duration
	LoginTTL       time.Duration
	CookieSecure   bool
	ShellRC        string
	AllowedOrigins []string
}

func Load() Config {
	cfg := Config{
		ListenAddr:     getenv("LISTEN_ADDR", ":8080"),
		DataDir:        getenv("DATA_DIR", "/data"),
		ClusterName:    getenv("CLUSTER_NAME", "in-cluster"),
		AdminUsername:  os.Getenv("ADMIN_USERNAME"),
		AdminPassword:  os.Getenv("ADMIN_PASSWORD"),
		IdleTimeout:    duration("SESSION_IDLE_TIMEOUT", 30*time.Minute),
		MaxLifetime:    duration("SESSION_MAX_LIFETIME", 8*time.Hour),
		LoginTTL:       duration("LOGIN_TTL", 12*time.Hour),
		CookieSecure:   boolean("COOKIE_SECURE", false),
		ShellRC:        getenv("SHELL_RC", "/opt/kubeshellgate/shell-integration.bash"),
		AllowedOrigins: splitCSV(os.Getenv("ALLOWED_ORIGINS")),
	}
	if cfg.IdleTimeout <= 0 {
		log.Fatal("SESSION_IDLE_TIMEOUT must be positive")
	}
	if cfg.MaxLifetime <= 0 {
		log.Fatal("SESSION_MAX_LIFETIME must be positive")
	}
	if cfg.LoginTTL <= 0 {
		log.Fatal("LOGIN_TTL must be positive")
	}
	return cfg
}

func getenv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func duration(key string, fallback time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		log.Fatalf("%s: %v", key, err)
	}
	return d
}

func boolean(key string, fallback bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		log.Fatalf("%s: %v", key, err)
	}
	return b
}

func splitCSV(v string) []string {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
