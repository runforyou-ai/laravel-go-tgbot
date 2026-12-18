package bot

import (
	"errors"
	"fmt"
	"time"
)

var (
	// ErrInvalidBotToken 表示 Telegram Bot Token 无效或已被吊销。
	ErrInvalidBotToken = errors.New("tgbot: invalid bot token")
	// ErrWebhookFailed 表示调用 Telegram setWebhook 或 deleteWebhook 失败。
	ErrWebhookFailed = errors.New("tgbot: webhook request failed")
	// ErrMediaTooLarge 表示 Telegram 媒体体积超出下载上限。
	ErrMediaTooLarge = errors.New("tgbot: media too large")
	// ErrMediaUnavailable 表示 Telegram 媒体不可用或无法拉取。
	ErrMediaUnavailable = errors.New("tgbot: media unavailable")
	// ErrForwardForbidden 表示源消息或会话禁止转发。
	ErrForwardForbidden = errors.New("tgbot: forward forbidden")
	// ErrForwardMessageNotFound 表示源消息不存在或无法定位。
	ErrForwardMessageNotFound = errors.New("tgbot: forward message not found")
	// ErrReactionInvalid 表示指定的回应表情不受 Telegram 支持。
	ErrReactionInvalid = errors.New("tgbot: reaction invalid")
	// ErrReactionsTooMany 表示目标消息的回应表情数量已达上限。
	ErrReactionsTooMany = errors.New("tgbot: too many reactions")
	// ErrReactionForbidden 表示当前机器人无权对该消息设置回应表情。
	ErrReactionForbidden = errors.New("tgbot: reaction forbidden")
)

// APIError 表示 Telegram Bot API 返回的非 ok 业务响应错误。
type APIError struct {
	Method      string // 调用的 Bot API 方法名
	Code        int    // Telegram error_code 或 HTTP 状态码
	Description string // Telegram 返回的 description
}

// Error 返回格式化后的 API 错误描述。
func (e *APIError) Error() string {
	if e == nil {
		return ""
	}
	if e.Description != "" {
		return fmt.Sprintf("telegram %s: code %d: %s", e.Method, e.Code, e.Description)
	}
	return fmt.Sprintf("telegram %s: code %d", e.Method, e.Code)
}

// WebhookError 表示调用 setWebhook / deleteWebhook 失败，并保留 Telegram 返回的具体原因。
type WebhookError struct {
	Reason string // Telegram 返回的失败原因
	Err    error  // 底层 API 或传输错误
}

// Error 返回格式化后的 Webhook 错误描述。
func (e *WebhookError) Error() string {
	if e == nil {
		return ""
	}
	if e.Reason != "" {
		return fmt.Sprintf("tgbot: webhook failed: %s", e.Reason)
	}
	if e.Err != nil {
		return fmt.Sprintf("tgbot: webhook failed: %v", e.Err)
	}
	return ErrWebhookFailed.Error()
}

// Unwrap 返回底层错误，供 errors.Is 与 errors.As 穿透检查。
func (e *WebhookError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// Is 使 errors.Is(err, ErrWebhookFailed) 对 WebhookError 返回 true。
func (e *WebhookError) Is(target error) bool {
	return target == ErrWebhookFailed
}

// FloodWaitError 表示 Telegram Bot API 返回 429 限流并指示退避重试等待时间。
type FloodWaitError struct {
	Err        error         // 底层错误
	RetryAfter time.Duration // 建议等待时长
}

// Error 返回包含限流等待时长的错误描述。
func (e *FloodWaitError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err != nil {
		return fmt.Sprintf("%v (retry after %s)", e.Err, e.RetryAfter)
	}
	return fmt.Sprintf("tgbot: rate limited (retry after %s)", e.RetryAfter)
}

// Unwrap 返回底层错误。
func (e *FloodWaitError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// RetryAfter 从错误链中提取 Telegram 限流退避时长。
func RetryAfter(err error) (time.Duration, bool) {
	var fw *FloodWaitError
	if errors.As(err, &fw) && fw.RetryAfter > 0 {
		return fw.RetryAfter, true
	}
	return 0, false
}

// PermanentError 表示客户端侧永久错误（如机器人被拉黑或会话不存在），调用方可直接终止重试。
type PermanentError struct {
	Err error // 底层错误
}

// Error 返回底层永久错误文本。
func (e *PermanentError) Error() string {
	if e == nil || e.Err == nil {
		return "tgbot: permanent error"
	}
	return e.Err.Error()
}

// Unwrap 返回底层错误。
func (e *PermanentError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// IsPermanent 报告错误链中是否包含不可重试的永久性错误。
func IsPermanent(err error) bool {
	var pe *PermanentError
	return errors.As(err, &pe)
}
