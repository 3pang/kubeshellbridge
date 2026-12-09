// Package config 从环境变量读取网关配置。
// 管理员口令只在审计库还没有用户时使用。之后以审计库中的记录为准。
package config

import (
	"log"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config 是进程配置。
type Config struct {
	ListenAddr     string        // HTTP 监听地址，例如 :8080
	DataDir        string        // 审计库和管理员主目录的父目录
	ClusterName    string        // 写入审计记录的集群名
	AdminUsername  string        // 首次启动时的管理员用户名
	AdminPassword  string        // 首次启动时的管理员口令，明文只存在于环境变量中
	IdleTimeout    time.Duration // 无键盘输入时，会话的最长保留时间
	MaxLifetime    time.Duration // 会话的最长时长
	LoginTTL       time.Duration // 登录 cookie 的有效时间
	CookieSecure   bool          // 为 true 时，cookie 只在 HTTPS 下发送
	ShellRC        string        // bash 的 --rcfile 路径
	AllowedOrigins []string      // 允许的 WebSocket 来源。空表示只允许与请求主机相同的来源
}

// Load 读取环境变量并返回配置。
// 时间值小于或等于 0 时，进程退出。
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
