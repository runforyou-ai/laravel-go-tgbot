package tgbot_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"

	tgbot "github.com/runforyou-ai/laravel-go-tgbot"
	"github.com/runforyou-ai/laravel-go-tgbot/bot"
)

func newTestApp(t *testing.T, extraEnv map[string]string, pkgOpts ...func(*tgbot.Config)) *laraveltest.Client {
	t.Helper()

	env := map[string]string{
		"APP_ENV":              "testing",
		"DATABASE_URL":         "",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"FEATURE_STORE":        "memory",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SESSION_DRIVER":       "memory",
		"WORKFLOW_STORE":       "memory",
	}
	for k, v := range extraEnv {
		env[k] = v
	}
	return laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{tgbot.New(pkgOpts...)},
	}, laraveltest.Env(env))
}

func TestConfigValidate(t *testing.T) {
	t.Parallel()

	if err := tgbot.DefaultConfig().Validate(); err != nil {
		t.Fatalf("DefaultConfig().Validate() 失败: %v", err)
	}
	badURL := tgbot.DefaultConfig()
	badURL.BaseURL = "ftp://invalid.example"
	if err := badURL.Validate(); err == nil {
		t.Fatal("非法协议的 BaseURL 应校验失败")
	}
	badTimeout := tgbot.DefaultConfig()
	badTimeout.Timeout = -1 * time.Second
	if err := badTimeout.Validate(); err == nil {
		t.Fatal("负数 Timeout 应校验失败")
	}
}

func TestPackageRegisterAndClient(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/bot123:tok/getMe" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"id":88,"username":"pkg_bot","first_name":"Pkg"}}`))
	}))
	defer srv.Close()

	app := newTestApp(t, nil, func(cfg *tgbot.Config) {
		cfg.BaseURL = srv.URL + "/"
		cfg.HTTPClient = srv.Client()
	})

	pkg := tgbot.From(app.Context())
	if pkg == nil {
		t.Fatal("tgbot.From(ctx) 返回 nil")
	}
	if pkg.Config().BaseURL != srv.URL {
		t.Fatalf("BaseURL = %q, want %q", pkg.Config().BaseURL, srv.URL)
	}
	info, err := pkg.Client().GetMe(context.Background(), "123:tok")
	if err != nil {
		t.Fatalf("pkg.Client().GetMe 失败: %v", err)
	}
	if info.ID != 88 || info.Username != "pkg_bot" {
		t.Fatalf("unexpected bot info: %+v", info)
	}
}

func TestPackageEnvAndConfigurePrecedence(t *testing.T) {
	t.Parallel()

	app := newTestApp(t, map[string]string{
		tgbot.DefaultAPIBaseURLEnv: "https://tg-mirror.example.com/",
	})

	pkg := tgbot.From(app.Context())
	if pkg.Client().BaseURL() != "https://tg-mirror.example.com" {
		t.Fatalf("BaseURL = %q, want https://tg-mirror.example.com", pkg.Client().BaseURL())
	}
	if pkg.Config().Timeout != bot.DefaultTimeout {
		t.Fatalf("Timeout = %v, want %v", pkg.Config().Timeout, bot.DefaultTimeout)
	}

	// configure 回调在环境变量之后执行，可以读取并覆盖或清空环境变量值。
	var seenEnvBase string
	clearedApp := newTestApp(t, map[string]string{
		tgbot.DefaultAPIBaseURLEnv: "https://tg-mirror.example.com/",
	}, func(cfg *tgbot.Config) {
		seenEnvBase = cfg.BaseURL
		cfg.BaseURL = ""
	})
	if seenEnvBase != "https://tg-mirror.example.com/" {
		t.Fatalf("configure 回调期望先读取到环境变量值，实际 %q", seenEnvBase)
	}
	if got := tgbot.From(clearedApp.Context()).Client().BaseURL(); got != bot.DefaultAPIBaseURL {
		t.Fatalf("清空 BaseURL 后期望回退默认地址 %q，实际 %q", bot.DefaultAPIBaseURL, got)
	}
}
