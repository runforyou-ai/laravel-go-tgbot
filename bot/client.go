// Package bot 提供零框架依赖的 Telegram Bot API HTTP 客户端、Markdown 到 Telegram HTML 编译器
// 与 Webhook Update 验签解码工具。
package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultAPIBaseURL 是 Telegram Bot API 的官方基地址。
	DefaultAPIBaseURL = "https://api.telegram.org"
	// DefaultTimeout 是未显式提供 http.Client 时的默认请求超时。
	DefaultTimeout = 30 * time.Second
	// MaxDownloadSize 是 Telegram Bot API getFile 与文件下载允许的最大体积（20 MiB）。
	MaxDownloadSize int64 = 20 << 20
	// UnknownSize 表示流式响应尚未提供确切文件长度。
	UnknownSize int64 = -1
	// defaultFloodWait 是 429 响应未携带 retry_after 时的默认退避等待时间。
	defaultFloodWait = 5 * time.Second
)

// availableReactions 是 Telegram Bot API 支持的标准回应表情集合（无 U+FE0F 规范形态）。
var availableReactions = []string{
	"👍", "👎", "❤", "🔥", "🥰", "👏", "😁", "🤔", "🤯", "😱", "🤬", "😢",
	"🎉", "🤩", "🤮", "💩", "🙏", "👌", "🕊", "🤡", "🥱", "🥴", "😍", "🐳",
	"❤‍🔥", "🌚", "🌭", "💯", "🤣", "⚡", "🍌", "🏆", "💔", "🤨", "😐", "🍓",
	"🍾", "💋", "🖕", "😈", "😴", "😭", "🤓", "👻", "👨‍💻", "👀", "🎃", "🙈",
	"😇", "😨", "🤝", "✍", "🤗", "🫡", "🎅", "🎄", "☃", "💅", "🤪", "🗿",
	"🆒", "💘", "🙉", "🦄", "😘", "💊", "🙊", "😎", "👾", "🤷‍♂", "🤷", "🤷‍♀", "😡",
}

// AvailableReactions 返回 Telegram Bot API 支持的标准回应表情切片副本。
func AvailableReactions() []string {
	return slices.Clone(availableReactions)
}

// CanonicalReactionEmoji 去除表情字符中的 U+FE0F 变体选择符，得到 Telegram 协议统一形态。
func CanonicalReactionEmoji(emoji string) string {
	return strings.ReplaceAll(strings.TrimSpace(emoji), "\uFE0F", "")
}

// Client 调用 Telegram Bot API，支持在测试中替换基地址与 HTTP 客户端。
type Client struct {
	http    *http.Client // 出站 HTTP 客户端
	baseURL string       // API 基地址（末尾无斜杠）
}

// BotInfo 是 getMe 返回的机器人基本信息。
type BotInfo struct {
	ID        int64  `json:"id"`         // 机器人数字 ID
	Username  string `json:"username"`   // 机器人 @username（不含 @）
	FirstName string `json:"first_name"` // 机器人显示名称
}

// SendOptions 控制发送消息与媒体时的引用回复与格式化模式。
type SendOptions struct {
	ReplyToMessageID int64  // 引用回复的目标 Telegram message_id
	ParseMode        string // 文本格式模式（如 "HTML"）
}

// FetchedMedia 封装从 Telegram Bot API 拉取到的媒体只读流与基础元数据。
type FetchedMedia struct {
	Body        io.ReadCloser // 媒体内容只读流，调用方负责关闭
	Filename    string        // 推导得到的文件名
	ContentType string        // 响应头或扩展名推导的 MIME 类型
	Size        int64         // 已知字节数，未知时为 UnknownSize
}

// NewClient 返回 Telegram Bot API 客户端；httpClient 为空时使用 DefaultTimeout 超时的标准客户端。
func NewClient(httpClient *http.Client, baseURL ...string) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: DefaultTimeout}
	}
	base := DefaultAPIBaseURL
	if len(baseURL) > 0 && strings.TrimSpace(baseURL[0]) != "" {
		base = strings.TrimRight(strings.TrimSpace(baseURL[0]), "/")
	}
	return &Client{http: httpClient, baseURL: base}
}

// BaseURL 返回当前客户端使用的 Bot API 基地址。
func (c *Client) BaseURL() string {
	return c.baseURL
}

// HTTPClient 返回当前客户端持有的底层 HTTP 客户端。
func (c *Client) HTTPClient() *http.Client {
	return c.http
}

// apiResponse 对应 Telegram Bot API 的统一外层 JSON 响应结构。
type apiResponse struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
	Parameters  *struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

// call 发送 JSON POST 请求到指定的 Bot API 方法。
func (c *Client) call(ctx context.Context, botToken, method string, body any) (json.RawMessage, int, string, error) {
	var raw []byte
	var err error
	if body != nil {
		raw, err = json.Marshal(body)
		if err != nil {
			return nil, 0, "", fmt.Errorf("encode telegram %s: %w", method, err)
		}
	} else {
		raw = []byte("{}")
	}
	endpoint := fmt.Sprintf("%s/bot%s/%s", c.baseURL, botToken, method)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, 0, "", fmt.Errorf("build telegram %s request: %w", method, RedactToken(err, botToken))
	}
	req.Header.Set("Content-Type", "application/json")
	return c.doRequest(req, botToken, method)
}

// callMultipart 以流式 io.Pipe 发送 multipart/form-data 媒体上传请求，避免将整个文件缓冲到内存。
func (c *Client) callMultipart(ctx context.Context, botToken, method string, fields map[string]string, fileField, filename string, fileBody io.Reader) (json.RawMessage, int, string, error) {
	if filename == "" {
		filename = "file"
	}
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	contentType := mw.FormDataContentType()

	go func() {
		var werr error
		defer func() {
			if closeErr := mw.Close(); closeErr != nil && werr == nil {
				werr = closeErr
			}
			_ = pw.CloseWithError(werr)
		}()
		for k, v := range fields {
			if v == "" {
				continue
			}
			if werr = mw.WriteField(k, v); werr != nil {
				return
			}
		}
		part, err := mw.CreateFormFile(fileField, filename)
		if err != nil {
			werr = err
			return
		}
		if _, err := io.Copy(part, fileBody); err != nil {
			werr = err
			return
		}
	}()

	endpoint := fmt.Sprintf("%s/bot%s/%s", c.baseURL, botToken, method)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, pr)
	if err != nil {
		_ = pr.Close()
		return nil, 0, "", fmt.Errorf("build telegram %s request: %w", method, RedactToken(err, botToken))
	}
	req.Header.Set("Content-Type", contentType)
	result, code, desc, err := c.doRequest(req, botToken, method)
	_ = pr.Close()
	return result, code, desc, err
}

// doRequest 执行 HTTP 请求并统一解码响应、提取 429 RetryAfter 与脱敏凭据。
func (c *Client) doRequest(req *http.Request, botToken, method string) (json.RawMessage, int, string, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, "", fmt.Errorf("call telegram api: %w", RedactToken(err, botToken))
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, resp.StatusCode, "", fmt.Errorf("read telegram response: %w", err)
	}
	var env apiResponse
	if err := json.Unmarshal(respBytes, &env); err != nil {
		return nil, resp.StatusCode, "", fmt.Errorf("telegram %s: http %d: %w", method, resp.StatusCode, err)
	}
	if !env.OK {
		code := env.ErrorCode
		if code == 0 {
			code = resp.StatusCode
		}
		apiErr := &APIError{Method: method, Code: code, Description: env.Description}
		if code == http.StatusTooManyRequests {
			delay := defaultFloodWait
			if env.Parameters != nil && env.Parameters.RetryAfter > 0 {
				delay = time.Duration(env.Parameters.RetryAfter) * time.Second
			}
			return nil, code, env.Description, &FloodWaitError{Err: apiErr, RetryAfter: delay}
		}
		return nil, code, env.Description, apiErr
	}
	return env.Result, resp.StatusCode, "", nil
}

// classifySendError 区分 429 限流重试、永久客户侧拒绝（401/403 及不可恢复的 400 语义错误）以及可重试故障。
func classifySendError(code int, desc string, err error) error {
	if err == nil {
		return nil
	}
	if _, ok := RetryAfter(err); ok {
		return err
	}
	if code == http.StatusUnauthorized || code == http.StatusForbidden {
		return &PermanentError{Err: err}
	}
	if code == http.StatusBadRequest {
		lower := strings.ToLower(desc)
		for _, marker := range []string{
			"chat not found",
			"user not found",
			"peer_id_invalid",
			"message is too long",
			"have no rights to send",
			"group chat was upgraded",
			"can't parse entities",
			"wrong file identifier",
			"chat_write_forbidden",
			"bot can't initiate",
		} {
			if strings.Contains(lower, marker) {
				return &PermanentError{Err: err}
			}
		}
	}
	return err
}

// GetMe 校验 Bot Token 有效性并返回机器人信息。
func (c *Client) GetMe(ctx context.Context, botToken string) (BotInfo, error) {
	result, code, _, err := c.call(ctx, botToken, "getMe", nil)
	if err != nil {
		if code == http.StatusUnauthorized || code == http.StatusNotFound {
			return BotInfo{}, fmt.Errorf("%w: %v", ErrInvalidBotToken, err)
		}
		return BotInfo{}, fmt.Errorf("telegram getMe: %w", err)
	}
	var info BotInfo
	if err := json.Unmarshal(result, &info); err != nil {
		return BotInfo{}, fmt.Errorf("decode telegram getMe: %w", err)
	}
	return info, nil
}

// SetWebhook 向 Telegram 注册 Webhook 地址与 secret_token，并订阅消息、编辑、群成员变更与表情回应更新。
func (c *Client) SetWebhook(ctx context.Context, botToken, webhookURL, secretToken string) error {
	payload := map[string]any{
		"url":          webhookURL,
		"secret_token": secretToken,
		"allowed_updates": []string{
			"message",
			"edited_message",
			"my_chat_member",
			"message_reaction",
			"message_reaction_count",
		},
	}
	if _, _, desc, err := c.call(ctx, botToken, "setWebhook", payload); err != nil {
		reason := desc
		if reason == "" {
			reason = err.Error()
		}
		return &WebhookError{Reason: reason, Err: err}
	}
	return nil
}

// DeleteWebhook 从 Telegram 移除当前机器人注册的 Webhook。
func (c *Client) DeleteWebhook(ctx context.Context, botToken string) error {
	if _, _, desc, err := c.call(ctx, botToken, "deleteWebhook", map[string]any{}); err != nil {
		reason := desc
		if reason == "" {
			reason = err.Error()
		}
		return &WebhookError{Reason: reason, Err: err}
	}
	return nil
}

// EditMessageText 原地修改指定文本消息的内容，返回 Telegram 的 edit_date（未变更时幂等成功）。
func (c *Client) EditMessageText(ctx context.Context, botToken, chatID string, messageID int64, text, parseMode string) (time.Time, error) {
	payload := map[string]any{
		"chat_id":    chatID,
		"message_id": messageID,
		"text":       text,
	}
	if parseMode != "" {
		payload["parse_mode"] = parseMode
	}
	result, code, desc, err := c.call(ctx, botToken, "editMessageText", payload)
	if err != nil {
		if strings.Contains(strings.ToLower(desc), "message is not modified") {
			return time.Now().UTC(), nil
		}
		return time.Time{}, classifySendError(code, desc, fmt.Errorf("telegram editMessageText: %w", err))
	}
	var res struct {
		EditDate int64 `json:"edit_date"`
	}
	_ = json.Unmarshal(result, &res)
	if res.EditDate > 0 {
		return time.Unix(res.EditDate, 0).UTC(), nil
	}
	return time.Now().UTC(), nil
}

// EditMessageCaption 原地修改指定媒体消息的说明文字，返回 Telegram 的 edit_date（未变更时幂等成功）。
func (c *Client) EditMessageCaption(ctx context.Context, botToken, chatID string, messageID int64, caption, parseMode string) (time.Time, error) {
	payload := map[string]any{
		"chat_id":    chatID,
		"message_id": messageID,
		"caption":    caption,
	}
	if parseMode != "" {
		payload["parse_mode"] = parseMode
	}
	result, code, desc, err := c.call(ctx, botToken, "editMessageCaption", payload)
	if err != nil {
		if strings.Contains(strings.ToLower(desc), "message is not modified") {
			return time.Now().UTC(), nil
		}
		return time.Time{}, classifySendError(code, desc, fmt.Errorf("telegram editMessageCaption: %w", err))
	}
	var res struct {
		EditDate int64 `json:"edit_date"`
	}
	_ = json.Unmarshal(result, &res)
	if res.EditDate > 0 {
		return time.Unix(res.EditDate, 0).UTC(), nil
	}
	return time.Now().UTC(), nil
}

// DeleteMessages 调用 deleteMessage（单条）或 deleteMessages（批量，每批最多 100 条）删除消息；消息不存在时幂等成功。
func (c *Client) DeleteMessages(ctx context.Context, botToken, chatID string, messageIDs []int64) error {
	if len(messageIDs) == 0 {
		return nil
	}
	const batchLimit = 100
	for start := 0; start < len(messageIDs); start += batchLimit {
		batch := messageIDs[start:min(start+batchLimit, len(messageIDs))]
		var (
			code int
			desc string
			err  error
		)
		if len(batch) == 1 {
			_, code, desc, err = c.call(ctx, botToken, "deleteMessage", map[string]any{
				"chat_id":    chatID,
				"message_id": batch[0],
			})
		} else {
			_, code, desc, err = c.call(ctx, botToken, "deleteMessages", map[string]any{
				"chat_id":     chatID,
				"message_ids": batch,
			})
		}
		if err != nil {
			lower := strings.ToLower(desc)
			if strings.Contains(lower, "message to delete not found") ||
				strings.Contains(lower, "message_id_invalid") ||
				strings.Contains(lower, "message can't be deleted") {
				continue
			}
			return classifySendError(code, desc, fmt.Errorf("telegram deleteMessages: %w", err))
		}
	}
	return nil
}

// ForwardMessages 经 Bot API forwardMessages 或 copyMessages 批量转发消息到目标会话，返回与 messageIDs 等长的新 message_id 列表。
func (c *Client) ForwardMessages(ctx context.Context, botToken, toChatID, fromChatID string, messageIDs []int64, dropAuthor bool) ([]int64, error) {
	if len(messageIDs) == 0 {
		return nil, nil
	}
	method := "forwardMessages"
	if dropAuthor {
		method = "copyMessages"
	}
	const batchLimit = 100
	out := make([]int64, 0, len(messageIDs))
	for start := 0; start < len(messageIDs); start += batchLimit {
		end := min(start+batchLimit, len(messageIDs))
		payload := map[string]any{
			"chat_id":      toChatID,
			"from_chat_id": fromChatID,
			"message_ids":  messageIDs[start:end],
		}
		result, code, desc, err := c.call(ctx, botToken, method, payload)
		if err != nil {
			lower := strings.ToLower(desc)
			switch {
			case strings.Contains(lower, "protected") || strings.Contains(lower, "can't be forwarded") || strings.Contains(lower, "forbids"):
				return nil, fmt.Errorf("%w: %v", ErrForwardForbidden, err)
			case strings.Contains(lower, "not found") || strings.Contains(lower, "message_ids") || strings.Contains(lower, "no messages"):
				return nil, fmt.Errorf("%w: %v", ErrForwardMessageNotFound, err)
			}
			return nil, classifySendError(code, desc, fmt.Errorf("telegram %s: %w", method, err))
		}
		var items []struct {
			MessageID int64 `json:"message_id"`
		}
		if err := json.Unmarshal(result, &items); err != nil {
			return nil, fmt.Errorf("decode telegram %s result: %w", method, err)
		}
		for _, it := range items {
			out = append(out, it.MessageID)
		}
	}
	return out, nil
}

// SetMessageReaction 设置或清空机器人对指定消息的表情回应；emojis 为空时清除已有回应。
func (c *Client) SetMessageReaction(ctx context.Context, botToken, chatID string, messageID int64, emojis []string) error {
	reaction := make([]map[string]string, 0, len(emojis))
	for _, raw := range emojis {
		em := CanonicalReactionEmoji(raw)
		if em == "" {
			continue
		}
		reaction = append(reaction, map[string]string{
			"type":  "emoji",
			"emoji": em,
		})
	}
	payload := map[string]any{
		"chat_id":    chatID,
		"message_id": messageID,
		"reaction":   reaction,
	}
	_, code, desc, err := c.call(ctx, botToken, "setMessageReaction", payload)
	if err != nil {
		lower := strings.ToLower(desc)
		switch {
		case strings.Contains(lower, "reaction_invalid"):
			return fmt.Errorf("%w: %v", ErrReactionInvalid, err)
		case strings.Contains(lower, "reactions_too_many"):
			return fmt.Errorf("%w: %v", ErrReactionsTooMany, err)
		case strings.Contains(lower, "message to react not found"),
			strings.Contains(lower, "chat not found"),
			strings.Contains(lower, "not enough rights"):
			return fmt.Errorf("%w: %v", ErrReactionForbidden, err)
		}
		return classifySendError(code, desc, fmt.Errorf("telegram setMessageReaction: %w", err))
	}
	return nil
}

// applySendOptions 将可选发送参数写入 JSON 请求负载。
func applySendOptions(payload map[string]any, opts []SendOptions) {
	if len(opts) == 0 {
		return
	}
	opt := opts[0]
	if opt.ReplyToMessageID > 0 {
		payload["reply_parameters"] = map[string]any{
			"message_id":                  opt.ReplyToMessageID,
			"allow_sending_without_reply": true,
		}
	}
	if opt.ParseMode != "" {
		payload["parse_mode"] = opt.ParseMode
	}
}

// applyMultipartSendOptions 将可选发送参数写入 multipart 表单字段。
func applyMultipartSendOptions(fields map[string]string, opts []SendOptions) {
	if len(opts) == 0 {
		return
	}
	opt := opts[0]
	if opt.ReplyToMessageID > 0 {
		rp, _ := json.Marshal(map[string]any{
			"message_id":                  opt.ReplyToMessageID,
			"allow_sending_without_reply": true,
		})
		fields["reply_parameters"] = string(rp)
	}
	if opt.ParseMode != "" {
		fields["parse_mode"] = opt.ParseMode
	}
}

// SendMessage 向指定 Telegram chat_id 发送文本消息，返回 Telegram 分配的 message_id。
func (c *Client) SendMessage(ctx context.Context, botToken, chatID, text string, opts ...SendOptions) (int64, error) {
	payload := map[string]any{
		"chat_id": chatID,
		"text":    text,
	}
	applySendOptions(payload, opts)
	result, code, desc, err := c.call(ctx, botToken, "sendMessage", payload)
	if err != nil {
		return 0, classifySendError(code, desc, fmt.Errorf("telegram sendMessage: %w", err))
	}
	var res struct {
		MessageID int64 `json:"message_id"`
	}
	if err := json.Unmarshal(result, &res); err != nil {
		return 0, fmt.Errorf("decode telegram sendMessage: %w", err)
	}
	return res.MessageID, nil
}

// SendPhoto 向指定 chat_id 发送图片消息，返回 Telegram 分配的 message_id。
func (c *Client) SendPhoto(ctx context.Context, botToken, chatID, filename string, body io.Reader, caption string, opts ...SendOptions) (int64, error) {
	fields := map[string]string{
		"chat_id": chatID,
		"caption": caption,
	}
	applyMultipartSendOptions(fields, opts)
	result, code, desc, err := c.callMultipart(ctx, botToken, "sendPhoto", fields, "photo", fallbackFilename(filename, "photo.jpg"), body)
	if err != nil {
		return 0, classifySendError(code, desc, fmt.Errorf("telegram sendPhoto: %w", err))
	}
	return parseMessageID(result)
}

// SendDocument 向指定 chat_id 发送通用文档附件，返回 Telegram 分配的 message_id。
func (c *Client) SendDocument(ctx context.Context, botToken, chatID, filename string, body io.Reader, caption string, opts ...SendOptions) (int64, error) {
	fields := map[string]string{
		"chat_id": chatID,
		"caption": caption,
	}
	applyMultipartSendOptions(fields, opts)
	result, code, desc, err := c.callMultipart(ctx, botToken, "sendDocument", fields, "document", fallbackFilename(filename, "document"), body)
	if err != nil {
		return 0, classifySendError(code, desc, fmt.Errorf("telegram sendDocument: %w", err))
	}
	return parseMessageID(result)
}

// SendVideo 向指定 chat_id 发送视频消息（支持流式播放），返回 Telegram 分配的 message_id。
func (c *Client) SendVideo(ctx context.Context, botToken, chatID, filename string, body io.Reader, caption string, durationSec, width, height int, opts ...SendOptions) (int64, error) {
	fields := map[string]string{
		"chat_id":            chatID,
		"caption":            caption,
		"supports_streaming": "true",
	}
	if durationSec > 0 {
		fields["duration"] = strconv.Itoa(durationSec)
	}
	if width > 0 {
		fields["width"] = strconv.Itoa(width)
	}
	if height > 0 {
		fields["height"] = strconv.Itoa(height)
	}
	applyMultipartSendOptions(fields, opts)
	result, code, desc, err := c.callMultipart(ctx, botToken, "sendVideo", fields, "video", fallbackFilename(filename, "video.mp4"), body)
	if err != nil {
		return 0, classifySendError(code, desc, fmt.Errorf("telegram sendVideo: %w", err))
	}
	return parseMessageID(result)
}

// SendVoice 向指定 chat_id 发送 OGG Opus 语音条消息，返回 Telegram 分配的 message_id。
func (c *Client) SendVoice(ctx context.Context, botToken, chatID, filename string, body io.Reader, caption string, durationSec int, opts ...SendOptions) (int64, error) {
	fields := map[string]string{
		"chat_id": chatID,
		"caption": caption,
	}
	if durationSec > 0 {
		fields["duration"] = strconv.Itoa(durationSec)
	}
	applyMultipartSendOptions(fields, opts)
	result, code, desc, err := c.callMultipart(ctx, botToken, "sendVoice", fields, "voice", fallbackFilename(filename, "voice.ogg"), body)
	if err != nil {
		return 0, classifySendError(code, desc, fmt.Errorf("telegram sendVoice: %w", err))
	}
	return parseMessageID(result)
}

// SendAudio 向指定 chat_id 发送音频文件消息，返回 Telegram 分配的 message_id。
func (c *Client) SendAudio(ctx context.Context, botToken, chatID, filename string, body io.Reader, caption string, durationSec int, opts ...SendOptions) (int64, error) {
	fields := map[string]string{
		"chat_id": chatID,
		"caption": caption,
	}
	if durationSec > 0 {
		fields["duration"] = strconv.Itoa(durationSec)
	}
	applyMultipartSendOptions(fields, opts)
	result, code, desc, err := c.callMultipart(ctx, botToken, "sendAudio", fields, "audio", fallbackFilename(filename, "audio.mp3"), body)
	if err != nil {
		return 0, classifySendError(code, desc, fmt.Errorf("telegram sendAudio: %w", err))
	}
	return parseMessageID(result)
}

// parseMessageID 从发送接口的 result 对象中解析 message_id。
func parseMessageID(result json.RawMessage) (int64, error) {
	var res struct {
		MessageID int64 `json:"message_id"`
	}
	if err := json.Unmarshal(result, &res); err != nil {
		return 0, fmt.Errorf("decode telegram message id: %w", err)
	}
	return res.MessageID, nil
}

// fallbackFilename 在文件名为空时返回对应媒体类型的默认文件名。
func fallbackFilename(name, fallback string) string {
	if strings.TrimSpace(name) != "" {
		return name
	}
	return fallback
}

// OpenFile 通过 getFile 解析 file_path 并流式打开 Telegram 文件内容；超过 maxBytes 或 MaxDownloadSize 时返回 ErrMediaTooLarge。
func (c *Client) OpenFile(ctx context.Context, botToken, fileID string, maxBytes int64) (*FetchedMedia, error) {
	limit := MaxDownloadSize
	if maxBytes > 0 && maxBytes < limit {
		limit = maxBytes
	}
	result, code, desc, err := c.call(ctx, botToken, "getFile", map[string]any{"file_id": fileID})
	if err != nil {
		lower := strings.ToLower(desc)
		if strings.Contains(lower, "too big") {
			return nil, ErrMediaTooLarge
		}
		if code == http.StatusBadRequest && (strings.Contains(lower, "file_id") || strings.Contains(lower, "not found")) {
			return nil, fmt.Errorf("%w: %v", ErrMediaUnavailable, err)
		}
		if code == http.StatusUnauthorized || code == http.StatusForbidden {
			return nil, &PermanentError{Err: fmt.Errorf("telegram getFile: %w", err)}
		}
		return nil, fmt.Errorf("telegram getFile: %w", err)
	}
	var info struct {
		FileID   string `json:"file_id"`
		FileSize int64  `json:"file_size"`
		FilePath string `json:"file_path"`
	}
	if err := json.Unmarshal(result, &info); err != nil {
		return nil, fmt.Errorf("decode telegram getFile: %w", err)
	}
	if info.FilePath == "" {
		return nil, fmt.Errorf("%w: empty file_path", ErrMediaUnavailable)
	}
	if info.FileSize > limit {
		return nil, ErrMediaTooLarge
	}

	fileURL := fmt.Sprintf("%s/file/bot%s/%s", c.baseURL, botToken, strings.TrimLeft(info.FilePath, "/"))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build telegram file request: %w", RedactToken(err, botToken))
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download telegram file: %w", RedactToken(err, botToken))
	}
	if resp.StatusCode == http.StatusNotFound {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("%w: http %d", ErrMediaUnavailable, resp.StatusCode)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		_ = resp.Body.Close()
		return nil, &PermanentError{Err: fmt.Errorf("telegram file download http %d", resp.StatusCode)}
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("telegram file download http %d", resp.StatusCode)
	}
	if resp.ContentLength > limit {
		_ = resp.Body.Close()
		return nil, ErrMediaTooLarge
	}

	filename := path.Base(info.FilePath)
	if filename == "." || filename == "/" || filename == "" {
		filename = "file"
	}
	contentType := resp.Header.Get("Content-Type")
	if contentType == "" || strings.HasPrefix(contentType, "application/octet-stream") {
		if ext := path.Ext(filename); ext != "" {
			if guessed := mime.TypeByExtension(ext); guessed != "" {
				contentType = guessed
			}
		}
	}
	size := resp.ContentLength
	if size <= 0 && info.FileSize > 0 {
		size = info.FileSize
	}
	if size <= 0 {
		size = UnknownSize
	}
	return &FetchedMedia{
		Body:        &boundedReadCloser{rc: resp.Body, remain: limit},
		Filename:    filename,
		ContentType: contentType,
		Size:        size,
	}, nil
}

// boundedReadCloser 在流式读取过程中限制最大字节数，实际正文超出上限时立即返回 ErrMediaTooLarge。
type boundedReadCloser struct {
	rc     io.ReadCloser
	remain int64
}

// Read 最多读取剩余允许字节数；若底层流还有多余数据则返回 ErrMediaTooLarge。
func (b *boundedReadCloser) Read(p []byte) (int, error) {
	if b.remain <= 0 {
		var probe [1]byte
		n, err := b.rc.Read(probe[:])
		if n > 0 {
			return 0, ErrMediaTooLarge
		}
		if err != nil {
			return 0, err
		}
		return 0, io.EOF
	}
	if int64(len(p)) > b.remain {
		p = p[:b.remain]
	}
	n, err := b.rc.Read(p)
	b.remain -= int64(n)
	return n, err
}

// Close 关闭底层响应体。
func (b *boundedReadCloser) Close() error { return b.rc.Close() }

// RedactToken 替换网络错误（包括 *url.Error 的 URL 字段）中的明文 Bot Token，防止凭据泄露到日志或错误记录。
func RedactToken(err error, botToken string) error {
	if err == nil || botToken == "" {
		return err
	}
	var ue *url.Error
	if errors.As(err, &ue) && strings.Contains(ue.URL, botToken) {
		clone := *ue
		clone.URL = strings.ReplaceAll(clone.URL, botToken, "[REDACTED]")
		return &clone
	}
	msg := err.Error()
	if strings.Contains(msg, botToken) {
		return errors.New(strings.ReplaceAll(msg, botToken, "[REDACTED]"))
	}
	return err
}
