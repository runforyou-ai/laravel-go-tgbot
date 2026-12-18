package tgbot

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"

	"github.com/runforyou-ai/laravel-go-tgbot/bot"
)

func newTestApp(t *testing.T, extraEnv map[string]string, pkgOpts ...func(*Config)) *laraveltest.Client {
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
		Packages: []laravel.Package{New(pkgOpts...)},
	}, laraveltest.Env(env))
}

func TestConfigValidate(t *testing.T) {
	t.Parallel()

	if err := DefaultConfig().Validate(); err != nil {
		t.Fatalf("DefaultConfig().Validate() 失败: %v", err)
	}
	badURL := DefaultConfig()
	badURL.BaseURL = "ftp://invalid.example"
	if err := badURL.Validate(); err == nil {
		t.Fatal("非法协议的 BaseURL 应校验失败")
	}
	badTimeout := DefaultConfig()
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

	app := newTestApp(t, nil, func(cfg *Config) {
		cfg.BaseURL = srv.URL + "/"
		cfg.HTTPClient = srv.Client()
	})

	pkg := From(app.Context())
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

func TestPackageEnvBaseURLFallback(t *testing.T) {
	t.Parallel()

	app := newTestApp(t, map[string]string{
		DefaultAPIBaseURLEnv: "https://tg-mirror.example.com/",
	})

	pkg := From(app.Context())
	if pkg == nil {
		t.Fatal("tgbot.From(ctx) 返回 nil")
	}
	if pkg.Client().BaseURL() != "https://tg-mirror.example.com" {
		t.Fatalf("BaseURL = %q, want https://tg-mirror.example.com", pkg.Client().BaseURL())
	}
	if pkg.Config().Timeout != bot.DefaultTimeout {
		t.Fatalf("Timeout = %v, want %v", pkg.Config().Timeout, bot.DefaultTimeout)
	}
}
