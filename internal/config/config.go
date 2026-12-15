// Package config 从 YAML 配置文件加载 llmgate 的全部配置。
// 所有配置只来自配置文件，不读取环境变量。
package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// DefaultPath 是未传 -config 时使用的默认配置文件路径。
const DefaultPath = "config.yaml"

// 默认值（与旧环境变量默认值保持一致；http_addr 沿用 :8080 以匹配本地 vite 代理）。
const (
	DefaultHTTPAddr        = ":8080"
	DefaultDBPath          = "./data/llmgate.db"
	DefaultGatewayPrefix   = "/"
	DefaultLogLevel        = "release"
	DefaultTZ              = "Asia/Shanghai"
	DefaultSessionTTLHours = 720
	DefaultShutdownGrace   = 280
)

// Config 是 llmgate 的全局配置，字段与 config.yaml 键一一对应。
type Config struct {
	// HTTPAddr 监听地址，默认 ":8080"
	HTTPAddr string `yaml:"http_addr"`
	// DBPath SQLite 数据库文件路径
	DBPath string `yaml:"db_path"`
	// AdminToken 管理端访问令牌（每次启动生效；留空则首次启动自动生成）
	AdminToken string `yaml:"admin_token"`
	// EncryptSeed API Key 加密种子（32 字节 hex 或任意口令，留空则首次启动自动生成）
	EncryptSeed string `yaml:"encrypt_seed"`
	// GatewayPrefix OpenAPI 网关前缀，默认 "/"
	GatewayPrefix string `yaml:"gateway_prefix"`
	// LogLevel gin 日志级别：debug / release
	LogLevel string `yaml:"log_level"`
	// TZ 应用时区，默认 Asia/Shanghai
	TZ string `yaml:"tz"`
	// Proxy 上游出站代理，如 socks5://127.0.0.1:7891 或 http://host:port；空=直连
	Proxy string `yaml:"proxy"`
	// TrustedProxies 受信反向代理（CIDR/IP 列表）。留空=不信任任何代理。
	TrustedProxies []string `yaml:"trusted_proxies"`
	// SessionTTLHours 会话有效期（小时），默认 720（30 天）。
	SessionTTLHours int `yaml:"session_ttl_hours"`
	// ShutdownGrace 优雅停机等待秒数，默认 280。
	ShutdownGrace int `yaml:"shutdown_grace"`
}

// Default 返回带默认值的配置。
func Default() *Config {
	return &Config{
		HTTPAddr:        DefaultHTTPAddr,
		DBPath:          DefaultDBPath,
		GatewayPrefix:   DefaultGatewayPrefix,
		LogLevel:        DefaultLogLevel,
		TZ:              DefaultTZ,
		SessionTTLHours: DefaultSessionTTLHours,
		ShutdownGrace:   DefaultShutdownGrace,
	}
}

// Load 从 path 读取并校验 YAML 配置；path 为空时使用 DefaultPath。
// 未知键会被拒绝（KnownFields），文件缺失的错误信息包含路径。
func Load(path string) (*Config, error) {
	if path == "" {
		path = DefaultPath
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open config %q: %w", path, err)
	}
	defer f.Close()

	cfg := Default()
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	if err := dec.Decode(cfg); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parse config %q: %w", path, err)
	}
	if err := cfg.normalize(); err != nil {
		return nil, fmt.Errorf("invalid config %q: %w", path, err)
	}
	return cfg, nil
}

// normalize 归一化空值/非正值并校验，语义与旧环境变量版本一致。
func (c *Config) normalize() error {
	if c.HTTPAddr == "" {
		c.HTTPAddr = DefaultHTTPAddr
	}
	if c.DBPath == "" {
		c.DBPath = DefaultDBPath
	}
	if c.GatewayPrefix == "" {
		c.GatewayPrefix = DefaultGatewayPrefix
	}
	if c.LogLevel == "" {
		c.LogLevel = DefaultLogLevel
	}
	if c.TZ == "" {
		c.TZ = DefaultTZ
	}
	if c.SessionTTLHours <= 0 {
		c.SessionTTLHours = DefaultSessionTTLHours
	}
	if c.ShutdownGrace <= 0 {
		c.ShutdownGrace = DefaultShutdownGrace
	}
	if len(c.TrustedProxies) > 0 {
		cleaned := make([]string, 0, len(c.TrustedProxies))
		for _, p := range c.TrustedProxies {
			if p = strings.TrimSpace(p); p != "" {
				cleaned = append(cleaned, p)
			}
		}
		c.TrustedProxies = cleaned
	}
	if c.GatewayPrefix != "/" && c.GatewayPrefix[0] != '/' {
		return errors.New("gateway_prefix must start with /")
	}
	return nil
}
