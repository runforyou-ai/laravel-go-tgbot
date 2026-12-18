package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClientCoreAPIs(t *testing.T) {
	t.Parallel()

	const token = "123456:SECRET-BOT-TOKEN"
	var lastMethod string
	var lastPayload map[string]any
	var lastMultipartField string
	var lastMultipartContent string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prefix := "/bot" + token + "/"
		if strings.HasPrefix(r.URL.Path, "/file/bot"+token+"/") {
			name := strings.TrimPrefix(r.URL.Path, "/file/bot"+token+"/")
			switch name {
			case "photos/ok.jpg":
				w.Header().Set("Content-Type", "image/jpeg")
				_, _ = w.Write([]byte("jpeg-bytes"))
			case "docs/stream-oversize.bin":
				// 使用 chunked 传输不发 Content-Length，验证 boundedReadCloser 流式截断。
				flusher, _ := w.(http.Flusher)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(bytes.Repeat([]byte("a"), 32))
				if flusher != nil {
					flusher.Flush()
				}
			default:
				http.NotFound(w, r)
			}
			return
		}
		if !strings.HasPrefix(r.URL.Path, prefix) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":401,"description":"Unauthorized"}`))
			return
		}
		method := strings.TrimPrefix(r.URL.Path, prefix)
		lastMethod = method
		lastPayload = nil
		lastMultipartField = ""
		lastMultipartContent = ""

		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Errorf("parse multipart: %v", err)
			}
			for field, files := range r.MultipartForm.File {
				lastMultipartField = field
				if len(files) > 0 {
					f, err := files[0].Open()
					if err == nil {
						data, _ := io.ReadAll(f)
						_ = f.Close()
						lastMultipartContent = string(data)
					}
				}
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":77}}`))
			return
		}

		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &lastPayload)

		switch method {
		case "getMe":
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":9001,"username":"desk_bot","first_name":"Desk Bot"}}`))
		case "setWebhook":
			if lastPayload["url"] == "https://bad.example/hook" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Webhook: bad host"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case "deleteWebhook":
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case "sendMessage":
			switch lastPayload["text"] {
			case "trigger-429":
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":12}}`))
				return
			case "trigger-403":
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":42}}`))
		case "editMessageText":
			if lastPayload["text"] == "same" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: message is not modified"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":42,"edit_date":1700000000}}`))
		case "deleteMessages":
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case "forwardMessages", "copyMessages":
			if lastPayload["from_chat_id"] == "protected" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: the chat forbids forwarding"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":[{"message_id":201},{"message_id":202}]}`))
		case "setMessageReaction":
			if lastPayload["chat_id"] == "bad-emoji" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: REACTION_INVALID"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case "getFile":
			switch lastPayload["file_id"] {
			case "file-ok":
				_, _ = w.Write([]byte(`{"ok":true,"result":{"file_id":"file-ok","file_size":10,"file_path":"photos/ok.jpg"}}`))
			case "file-too-big":
				_, _ = w.Write([]byte(`{"ok":true,"result":{"file_id":"file-too-big","file_size":99999999,"file_path":"photos/big.jpg"}}`))
			case "file-stream-oversize":
				_, _ = w.Write([]byte(`{"ok":true,"result":{"file_id":"file-stream-oversize","file_size":0,"file_path":"docs/stream-oversize.bin"}}`))
			default:
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: invalid file_id"}`))
			}
		default:
			t.Errorf("unexpected method: %s", method)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := NewClient(srv.Client(), srv.URL)
	ctx := context.Background()

	info, err := cli.GetMe(ctx, token)
	if err != nil {
		t.Fatalf("GetMe: %v", err)
	}
	if info.ID != 9001 || info.Username != "desk_bot" {
		t.Fatalf("GetMe got %+v", info)
	}

	if _, err := cli.GetMe(ctx, "wrong-token"); !errors.Is(err, ErrInvalidBotToken) {
		t.Fatalf("expected ErrInvalidBotToken, got %v", err)
	}

	if err := cli.SetWebhook(ctx, token, "https://ok.example/hook", "sec"); err != nil {
		t.Fatalf("SetWebhook: %v", err)
	}
	err = cli.SetWebhook(ctx, token, "https://bad.example/hook", "sec")
	if !errors.Is(err, ErrWebhookFailed) {
		t.Fatalf("expected ErrWebhookFailed, got %v", err)
	}
	var whErr *WebhookError
	if !errors.As(err, &whErr) || !strings.Contains(whErr.Reason, "bad host") {
		t.Fatalf("expected WebhookError reason, got %v", err)
	}
	if err := cli.DeleteWebhook(ctx, token); err != nil {
		t.Fatalf("DeleteWebhook: %v", err)
	}

	msgID, err := cli.SendMessage(ctx, token, "1001", "hello", SendOptions{ReplyToMessageID: 9, ParseMode: "HTML"})
	if err != nil || msgID != 42 {
		t.Fatalf("SendMessage got (%d, %v)", msgID, err)
	}

	_, err = cli.SendMessage(ctx, token, "1001", "trigger-429")
	if wait, ok := RetryAfter(err); !ok || wait != 12*time.Second {
		t.Fatalf("expected RetryAfter=12s, got (%v, %v, err=%v)", wait, ok, err)
	}

	_, err = cli.SendMessage(ctx, token, "1001", "trigger-403")
	if !IsPermanent(err) {
		t.Fatalf("expected PermanentError, got %v", err)
	}

	photoID, err := cli.SendPhoto(ctx, token, "1001", "pic.png", strings.NewReader("png-data"), "cap")
	if err != nil || photoID != 77 || lastMethod != "sendPhoto" || lastMultipartField != "photo" || lastMultipartContent != "png-data" {
		t.Fatalf("SendPhoto unexpected result: id=%d method=%s field=%s content=%q err=%v", photoID, lastMethod, lastMultipartField, lastMultipartContent, err)
	}

	editedAt, err := cli.EditMessageText(ctx, token, "1001", 42, "updated", "HTML")
	if err != nil || editedAt.Unix() != 1700000000 {
		t.Fatalf("EditMessageText got (%v, %v)", editedAt, err)
	}
	if _, err := cli.EditMessageText(ctx, token, "1001", 42, "same", ""); err != nil {
		t.Fatalf("EditMessageText idempotent failed: %v", err)
	}

	if err := cli.DeleteMessages(ctx, token, "1001", []int64{42, 43}); err != nil {
		t.Fatalf("DeleteMessages: %v", err)
	}

	ids, err := cli.ForwardMessages(ctx, token, "2002", "1001", []int64{10, 11}, true)
	if err != nil || len(ids) != 2 || ids[0] != 201 || lastMethod != "copyMessages" {
		t.Fatalf("ForwardMessages copy got (%v, method=%s, err=%v)", ids, lastMethod, err)
	}
	if _, err := cli.ForwardMessages(ctx, token, "2002", "protected", []int64{10}, false); !errors.Is(err, ErrForwardForbidden) {
		t.Fatalf("expected ErrForwardForbidden, got %v", err)
	}

	if err := cli.SetMessageReaction(ctx, token, "1001", 42, []string{"❤️"}); err != nil {
		t.Fatalf("SetMessageReaction: %v", err)
	}
	if err := cli.SetMessageReaction(ctx, token, "bad-emoji", 42, []string{"?"}); !errors.Is(err, ErrReactionInvalid) {
		t.Fatalf("expected ErrReactionInvalid, got %v", err)
	}

	media, err := cli.OpenFile(ctx, token, "file-ok", 1024)
	if err != nil {
		t.Fatalf("OpenFile ok: %v", err)
	}
	data, err := io.ReadAll(media.Body)
	_ = media.Body.Close()
	if err != nil || string(data) != "jpeg-bytes" || media.Filename != "ok.jpg" {
		t.Fatalf("OpenFile read got (%q, %s, %v)", string(data), media.Filename, err)
	}

	if _, err := cli.OpenFile(ctx, token, "file-too-big", 1024); !errors.Is(err, ErrMediaTooLarge) {
		t.Fatalf("expected ErrMediaTooLarge, got %v", err)
	}
	if _, err := cli.OpenFile(ctx, token, "missing", 1024); !errors.Is(err, ErrMediaUnavailable) {
		t.Fatalf("expected ErrMediaUnavailable, got %v", err)
	}

	oversize, err := cli.OpenFile(ctx, token, "file-stream-oversize", 16)
	if err != nil {
		t.Fatalf("OpenFile stream-oversize open: %v", err)
	}
	_, readErr := io.ReadAll(oversize.Body)
	_ = oversize.Body.Close()
	if !errors.Is(readErr, ErrMediaTooLarge) {
		t.Fatalf("expected ErrMediaTooLarge on bounded read, got %v", readErr)
	}
}

func TestRedactTokenOnNetworkError(t *testing.T) {
	t.Parallel()

	const secret = "99999:SUPER-SECRET-TOKEN"
	cli := NewClient(&http.Client{Timeout: 50 * time.Millisecond}, "http://127.0.0.1:1")
	_, err := cli.SendMessage(context.Background(), secret, "123", "hi")
	if err == nil {
		t.Fatal("expected network error")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("error leaked raw bot token: %s", err.Error())
	}
	if !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("expected [REDACTED] placeholder in error: %s", err.Error())
	}
}

func TestFormatMarkdown(t *testing.T) {
	t.Parallel()

	src := strings.Join([]string{
		"## 订单核查结果",
		"",
		"您好，**订单 #88** 已 *发货*，~~旧单号~~已作废，调用 `checkOrder()` 可查询。",
		"",
		"> 物流单号将在 2 小时内更新",
		"",
		"- [x] 已出库",
		"- [ ] 派送中",
		"",
		"详情见 [帮助中心](https://help.example.com) 与 [危险链接](javascript:alert(1)) <script>x</script>",
		"",
		"```go",
		`fmt.Println("hi <tag>")`,
		"```",
	}, "\n")

	out, mode := FormatMarkdown(src, []Mention{
		{Name: "Alice", ExternalID: "12345"},
	})
	if mode != "HTML" {
		t.Fatalf("期望 parse_mode=HTML，实际 %q", mode)
	}
	for _, want := range []string{
		`<a href="tg://user?id=12345">@Alice</a>`,
		`<b>订单核查结果</b>`,
		`<b>订单 #88</b>`,
		`<i>发货</i>`,
		`<s>旧单号</s>`,
		`<code>checkOrder()</code>`,
		`<blockquote>物流单号将在 2 小时内更新</blockquote>`,
		`• ☑ 已出库`,
		`• ☐ 派送中`,
		`<a href="https://help.example.com">帮助中心</a>`,
		`<pre><code class="language-go">fmt.Println(&#34;hi &lt;tag&gt;&#34;)`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("Telegram HTML 缺少片段 %q\n实际输出:\n%s", want, out)
		}
	}
	if strings.Contains(out, "javascript:") || strings.Contains(out, "<script>") {
		t.Errorf("Telegram HTML 泄露了危险内容:\n%s", out)
	}
}

func TestWebhookHelpers(t *testing.T) {
	t.Parallel()

	if !VerifyWebhookSecret("abc-123", "abc-123") {
		t.Fatal("VerifyWebhookSecret should match equal secrets")
	}
	if VerifyWebhookSecret("abc-123", "abc-124") || VerifyWebhookSecret("", "") {
		t.Fatal("VerifyWebhookSecret should reject empty or mismatched secrets")
	}

	upd, err := DecodeUpdate(strings.NewReader(`{"update_id":10,"message":{"message_id":5,"chat":{"id":-100,"type":"supergroup"},"text":"@desk_bot 你好"}}`), 0)
	if err != nil {
		t.Fatalf("DecodeUpdate: %v", err)
	}
	if upd.UpdateID != 10 || upd.Message == nil || !IsGroupMessageForBot(upd.Message, 9001, "desk_bot") {
		t.Fatalf("unexpected decoded update: %+v", upd)
	}
	if got := StripBotMention(upd.Message.Text, "desk_bot"); got != "你好" {
		t.Fatalf("StripBotMention got %q, want 你好", got)
	}

	if k, _, ok := ReactionKey(ReactionType{Type: "emoji", Emoji: "❤️"}); !ok || k != "❤" {
		t.Fatalf("ReactionKey emoji got (%q, %v)", k, ok)
	}
	if k, disp, ok := ReactionKey(ReactionType{Type: "custom_emoji", CustomEmojiID: "55"}); !ok || k != "tg:custom:55" || disp != "✨" {
		t.Fatalf("ReactionKey custom_emoji got (%q, %q, %v)", k, disp, ok)
	}
	if k, disp, ok := ReactionKey(ReactionType{Type: "paid"}); !ok || k != "tg:paid" || disp != "⭐" {
		t.Fatalf("ReactionKey paid got (%q, %q, %v)", k, disp, ok)
	}
}
