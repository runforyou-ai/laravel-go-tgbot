# laravel-go-tgbot

面向 [Laravel for Go](https://go.laravel.com) 的 Telegram Bot API 扩展包，采用双层解耦结构：

- 根包 `github.com/runforyou-ai/laravel-go-tgbot`（包名 `tgbot`）：实现 `laravel.Package`，向 Laravel Go 应用容器注册共享 `*bot.Client`，支持注入自定义出站 `*http.Client`（如 SSRF 防护客户端）、超时配置与 `TGBOT_API_BASE_URL` 环境变量覆盖。
- 纯 Go 子包 `github.com/runforyou-ai/laravel-go-tgbot/bot`（包名 `bot`）：零框架依赖，仅依赖 Go 标准库与 `goldmark`，可在任意 Go 项目中单独使用。

## 特性

- **完整 Bot API 客户端**：涵盖 `GetMe`、`SetWebhook`、`DeleteWebhook`、`SendMessage`、流式 `io.Pipe` multipart 媒体发送（`SendPhoto`、`SendDocument`、`SendVideo`、`SendVoice`、`SendAudio`）、`EditMessageText`、`EditMessageCaption`、`DeleteMessages`（单条自动走 `deleteMessage`、多条自动分批走 `deleteMessages`）、`ForwardMessages` / `copyMessages`、`SetMessageReaction` 以及带体积上限保护的流式 `OpenFile`。
- **结构化错误分类与凭据脱敏**：区分 429 限流重试（`FloodWaitError` / `RetryAfter`）、客户端永久错误（`PermanentError` / `IsPermanent`）、Webhook 失败原因（`WebhookError` / `ErrWebhookFailed`）与各类业务哨兵错误；网络错误经 `RedactToken` 自动隐藏明文 Bot Token。
- **Markdown → Telegram HTML 编译器**：基于 `goldmark` + GFM 语法树安全编译标题、列表、任务清单、表格、引用、代码块与链接（内置安全 URL 协议校验），支持结构化 `@` 提及 HTML 渲染与 UTF-16 长文本拆片。
- **Webhook 验签与解码工具**：提供常量时间 `VerifyWebhookSecret`、有界 JSON 解码 `DecodeUpdate`、Update/Message/Reaction/Forward/Media 全套结构体、表情键规范化 `ReactionKey` 与群内触发判定。

## 安装与接入

```shell
go get github.com/runforyou-ai/laravel-go-tgbot
```

在 `bootstrap/app.go` 中注册扩展包：

```go
package bootstrap

import (
	"net/http"
	"time"

	tgbot "github.com/runforyou-ai/laravel-go-tgbot"
	laravel "go.laravel.com"
)

func Options() laravel.Options {
	return laravel.Options{
		Packages: []laravel.Package{
			tgbot.New(func(cfg *tgbot.Config) {
				cfg.HTTPClient = &http.Client{Timeout: 2 * time.Minute}
			}),
		},
	}
}
```

在业务处理器或服务中通过上下文取出客户端：

```go
pkg := tgbot.From(ctx)
info, err := pkg.Client().GetMe(ctx, botToken)
```

独立使用纯 Go 子包（无需 Laravel Go）：

```go
import "github.com/runforyou-ai/laravel-go-tgbot/bot"

cli := bot.NewClient(nil)
htmlText, parseMode := bot.FormatMarkdown("**订单 #88** 已发货", nil)
msgID, err := cli.SendMessage(ctx, botToken, chatID, htmlText, bot.SendOptions{
	ParseMode: parseMode,
})
```

## 环境变量

| 变量 | 说明 | 默认值 |
| :--- | :--- | :--- |
| `TGBOT_API_BASE_URL` | 自定义 Telegram Bot API 基地址（如本地 Bot API Server 或代理网关） | `https://api.telegram.org` |
