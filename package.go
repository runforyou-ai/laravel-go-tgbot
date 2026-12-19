// Package tgbot 为 Laravel Go 应用提供 Telegram Bot API 协议扩展包：通过 laravel.Package
// 接入应用容器、配置与出站 HTTP 客户端，并暴露零框架依赖的子包 bot（github.com/runforyou-ai/laravel-go-tgbot/bot）。
//
// 在 bootstrap/app.go 中安装扩展包：
//
//	laravel.Options{
//		Packages: []laravel.Package{
//			tgbot.New(),
//		},
//	}
package tgbot

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	laravel "go.laravel.com"

	"github.com/runforyou-ai/laravel-go-tgbot/bot"
)

const (
	// DefaultAPIBaseURLEnv 是默认读取自定义 Telegram Bot API 基地址的环境变量名。
	DefaultAPIBaseURLEnv = "TGBOT_API_BASE_URL"
)

// Config 定义 tgbot 扩展包的 API 基地址、环境变量覆盖与底层出站 HTTP 客户端配置。
type Config struct {
	BaseURL    string        // 显式指定的 Bot API 基地址；非空时优先于 BaseURLEnv，留空使用 bot.DefaultAPIBaseURL
	BaseURLEnv string        // 读取 Bot API 基地址的环境变量名，默认 TGBOT_API_BASE_URL
	HTTPClient *http.Client  // 可选：自定义出站 HTTP 客户端（如带 SSRF 防护与长超时）
	Timeout    time.Duration // 未提供 HTTPClient 时的默认请求超时，默认 bot.DefaultTimeout
}

// DefaultConfig 返回 tgbot 扩展包的默认配置。
func DefaultConfig() Config {
	return Config{
		BaseURLEnv: DefaultAPIBaseURLEnv,
		Timeout:    bot.DefaultTimeout,
	}
}

// Validate 校验 Config 字段取值是否合法。
func (c Config) Validate() error {
	if c.Timeout < 0 {
		return fmt.Errorf("tgbot: Timeout 不能为负数 (%s)", c.Timeout)
	}
	if base := strings.TrimSpace(c.BaseURL); base != "" {
		u, err := url.Parse(base)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("tgbot: BaseURL 必须为合法 http:// 或 https:// 地址，实际 %q", base)
		}
	}
	return nil
}

// Package 向 Laravel Go 应用注册 Telegram Bot API 客户端服务。
type Package struct {
	configure []func(cfg *Config)

	mu     sync.RWMutex
	cfg    Config
	client *bot.Client
}

// New 创建 tgbot 扩展包实例；可选的 configure 回调依次覆盖默认配置。
func New(configure ...func(cfg *Config)) *Package {
	return &Package{configure: configure}
}

// Register 幂等解析配置、构造共享 *bot.Client 并将自身注册到 Laravel Go 应用服务容器中。
// 配置按默认配置 -> app.Env() 环境变量 -> configure 回调的顺序生效。
func (p *Package) Register(app *laravel.Registrar) error {
	cfg := DefaultConfig()
	if app.Env() != nil && strings.TrimSpace(cfg.BaseURLEnv) != "" {
		cfg.BaseURL = strings.TrimSpace(app.Env().String(cfg.BaseURLEnv, ""))
	}
	envBaseURL := cfg.BaseURL
	defaultEnvName := cfg.BaseURLEnv

	for _, change := range p.configure {
		if change != nil {
			change(&cfg)
		}
	}
	if app.Env() != nil && cfg.BaseURLEnv != defaultEnvName && cfg.BaseURL == envBaseURL {
		if envName := strings.TrimSpace(cfg.BaseURLEnv); envName != "" {
			cfg.BaseURL = strings.TrimSpace(app.Env().String(envName, ""))
		} else {
			cfg.BaseURL = ""
		}
	}

	cfg.BaseURL = strings.TrimSpace(cfg.BaseURL)
	if cfg.BaseURL == "" {
		cfg.BaseURL = bot.DefaultAPIBaseURL
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.Timeout == 0 {
		cfg.Timeout = bot.DefaultTimeout
	}
	if err := cfg.Validate(); err != nil {
		return err
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: cfg.Timeout}
	}
	cli := bot.NewClient(httpClient, cfg.BaseURL)

	p.mu.Lock()
	p.cfg = cfg
	p.client = cli
	p.mu.Unlock()

	app.Services(p)
	return nil
}

// From 从 Laravel Go 应用或请求上下文中取出已注册的 *Package 实例。
func From(ctx context.Context) *Package {
	return laravel.ServicesOf[*Package](ctx)
}

// Config 返回当前生效配置的副本。
func (p *Package) Config() Config {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.cfg
}

// Client 返回当前扩展包托管的 *bot.Client 实例。
func (p *Package) Client() *bot.Client {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.client
}
