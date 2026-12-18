package bot

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"strings"
)

const (
	// SecretHeader 是 Telegram 官方 Webhook 鉴权请求头名称。
	SecretHeader = "X-Telegram-Bot-Api-Secret-Token"
	// DefaultMaxWebhookBodyBytes 是解码单个 Webhook Update 请求体的默认字节上限（1 MiB）。
	DefaultMaxWebhookBodyBytes int64 = 1 << 20
	// ReactionPaidKey 是 Telegram 付费表情（Paid Reaction）的规范标识。
	ReactionPaidKey = "tg:paid"
	// ReactionCustomPrefix 是 Telegram 自定义表情（Custom Emoji）的标识前缀。
	ReactionCustomPrefix = "tg:custom:"
)

// VerifyWebhookSecret 以常量时间比较校验 Webhook secret_token 请求头。
func VerifyWebhookSecret(expected, provided string) bool {
	if expected == "" || provided == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(provided)) == 1
}

// DecodeUpdate 在字节上限内解码 Telegram Bot API Webhook 推送的 Update JSON。
func DecodeUpdate(r io.Reader, maxBytes int64) (Update, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxWebhookBodyBytes
	}
	var upd Update
	if err := json.NewDecoder(io.LimitReader(r, maxBytes)).Decode(&upd); err != nil {
		return Update{}, err
	}
	return upd, nil
}

// Update 对应 Telegram Bot API 推送的顶层更新对象。
type Update struct {
	UpdateID             int64                       `json:"update_id"`
	Message              *Message                    `json:"message"`
	EditedMessage        *Message                    `json:"edited_message"`
	MyChatMember         *ChatMemberUpdated          `json:"my_chat_member"`
	MessageReaction      *MessageReactionUpdated     `json:"message_reaction"`
	MessageReactionCount *MessageReactionCountUpdate `json:"message_reaction_count"`
}

// ReactionType 对应 Bot API 的 ReactionType 对象（emoji / custom_emoji / paid）。
type ReactionType struct {
	Type          string `json:"type"`
	Emoji         string `json:"emoji"`
	CustomEmojiID string `json:"custom_emoji_id"`
}

// ReactionKey 将 Bot API 推送的 ReactionType 映射为规范表情键与展示文本。
func ReactionKey(r ReactionType) (emoji, display string, ok bool) {
	switch r.Type {
	case "emoji":
		key := CanonicalReactionEmoji(r.Emoji)
		if key == "" {
			return "", "", false
		}
		return key, "", true
	case "custom_emoji":
		id := strings.TrimSpace(r.CustomEmojiID)
		if id == "" {
			return "", "", false
		}
		return ReactionCustomPrefix + id, "✨", true
	case "paid":
		return ReactionPaidKey, "⭐", true
	default:
		return "", "", false
	}
}

// MessageReactionUpdated 对应 Bot API message_reaction 事件（单用户表情增量变更）。
type MessageReactionUpdated struct {
	Chat        Chat           `json:"chat"`
	MessageID   int64          `json:"message_id"`
	User        *User          `json:"user"`
	ActorChat   *Chat          `json:"actor_chat"`
	Date        int64          `json:"date"`
	OldReaction []ReactionType `json:"old_reaction"`
	NewReaction []ReactionType `json:"new_reaction"`
}

// ReactionCount 对应 Bot API ReactionCount 对象。
type ReactionCount struct {
	Type       ReactionType `json:"type"`
	TotalCount int          `json:"total_count"`
}

// MessageReactionCountUpdate 对应 Bot API message_reaction_count 事件（匿名汇总计数快照）。
type MessageReactionCountUpdate struct {
	Chat      Chat            `json:"chat"`
	MessageID int64           `json:"message_id"`
	Date      int64           `json:"date"`
	Reactions []ReactionCount `json:"reactions"`
}

// ChatMemberUpdated 对应 Bot API my_chat_member 事件。
type ChatMemberUpdated struct {
	Chat          Chat       `json:"chat"`
	NewChatMember ChatMember `json:"new_chat_member"`
}

// ChatMember 描述群成员状态信息。
type ChatMember struct {
	Status string `json:"status"`
}

// MessageEntity 描述消息文本或说明文字中的实体范围。
type MessageEntity struct {
	Type   string `json:"type"`
	Offset int    `json:"offset"`
	Length int    `json:"length"`
	URL    string `json:"url,omitempty"`
	User   *User  `json:"user,omitempty"`
}

// ReplyRef 是被引用消息的精简信息，用于关联引用回复和识别群内回复机器人。
type ReplyRef struct {
	MessageID int64 `json:"message_id"`
	From      *User `json:"from"`
}

// ForwardOrigin 对应 Bot API 7.0+ MessageOrigin 结构。
type ForwardOrigin struct {
	Type            string `json:"type"`
	Date            int64  `json:"date"`
	SenderUser      *User  `json:"sender_user"`
	SenderUserName  string `json:"sender_user_name"`
	SenderChat      *Chat  `json:"sender_chat"`
	Chat            *Chat  `json:"chat"`
	MessageID       int64  `json:"message_id"`
	AuthorSignature string `json:"author_signature"`
}

// Message 对应 Telegram Bot API 的入站消息与编辑消息结构。
type Message struct {
	MessageID           int64           `json:"message_id"`
	EditDate            int64           `json:"edit_date"`
	From                *User           `json:"from"`
	Chat                Chat            `json:"chat"`
	Text                string          `json:"text"`
	Caption             string          `json:"caption"`
	Entities            []MessageEntity `json:"entities"`
	CaptionEntities     []MessageEntity `json:"caption_entities"`
	ReplyToMessage      *ReplyRef       `json:"reply_to_message"`
	HasProtectedContent bool            `json:"has_protected_content"`
	ForwardOrigin       *ForwardOrigin  `json:"forward_origin"`
	ForwardFrom         *User           `json:"forward_from"`
	ForwardFromChat     *Chat           `json:"forward_from_chat"`
	ForwardFromMsgID    int64           `json:"forward_from_message_id"`
	ForwardSignature    string          `json:"forward_signature"`
	ForwardSenderName   string          `json:"forward_sender_name"`
	ForwardDate         int64           `json:"forward_date"`
	Photo               []PhotoSize     `json:"photo"`
	Video               *Video          `json:"video"`
	VideoNote           *VideoNote      `json:"video_note"`
	Animation           *Video          `json:"animation"`
	Voice               *Voice          `json:"voice"`
	Audio               *Audio          `json:"audio"`
	Sticker             *Sticker        `json:"sticker"`
	Document            *Document       `json:"document"`
}

// User 对应 Telegram Bot API 的 User 结构。
type User struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

// Chat 对应 Telegram Bot API 的 Chat 结构。
type Chat struct {
	ID       int64  `json:"id"`
	Type     string `json:"type"`
	Title    string `json:"title"`
	Username string `json:"username"`
}

// PhotoSize 对应图片或缩略图尺寸元数据。
type PhotoSize struct {
	FileID   string `json:"file_id"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	FileSize int64  `json:"file_size"`
}

// Video 对应视频与动图媒体元数据。
type Video struct {
	FileID    string     `json:"file_id"`
	Width     int        `json:"width"`
	Height    int        `json:"height"`
	Duration  int        `json:"duration"`
	FileName  string     `json:"file_name"`
	MimeType  string     `json:"mime_type"`
	FileSize  int64      `json:"file_size"`
	Thumbnail *PhotoSize `json:"thumbnail"`
}

// VideoNote 对应圆形小视频媒体元数据。
type VideoNote struct {
	FileID    string     `json:"file_id"`
	Length    int        `json:"length"`
	Duration  int        `json:"duration"`
	FileSize  int64      `json:"file_size"`
	Thumbnail *PhotoSize `json:"thumbnail"`
}

// Voice 对应语音条媒体元数据。
type Voice struct {
	FileID   string `json:"file_id"`
	Duration int    `json:"duration"`
	MimeType string `json:"mime_type"`
	FileSize int64  `json:"file_size"`
}

// Audio 对应音频文件元数据。
type Audio struct {
	FileID    string     `json:"file_id"`
	Duration  int        `json:"duration"`
	Performer string     `json:"performer"`
	Title     string     `json:"title"`
	FileName  string     `json:"file_name"`
	MimeType  string     `json:"mime_type"`
	FileSize  int64      `json:"file_size"`
	Thumbnail *PhotoSize `json:"thumbnail"`
}

// Sticker 对应贴纸媒体元数据。
type Sticker struct {
	FileID     string     `json:"file_id"`
	Width      int        `json:"width"`
	Height     int        `json:"height"`
	IsAnimated bool       `json:"is_animated"`
	IsVideo    bool       `json:"is_video"`
	Emoji      string     `json:"emoji"`
	FileSize   int64      `json:"file_size"`
	Thumbnail  *PhotoSize `json:"thumbnail"`
}

// Document 对应通用文件附件元数据。
type Document struct {
	FileID    string     `json:"file_id"`
	FileName  string     `json:"file_name"`
	MimeType  string     `json:"mime_type"`
	FileSize  int64      `json:"file_size"`
	Thumbnail *PhotoSize `json:"thumbnail"`
}

// IsGroupMessageForBot 判断群消息是否显式触发了当前机器人：@机器人、以 /command 发起命令，或直接回复机器人的消息。
func IsGroupMessageForBot(msg *Message, botID int64, botUsername string) bool {
	if msg == nil {
		return false
	}
	if msg.ReplyToMessage != nil && msg.ReplyToMessage.From != nil {
		rf := msg.ReplyToMessage.From
		if (botID > 0 && rf.ID == botID) || (botUsername != "" && strings.EqualFold(rf.Username, botUsername)) {
			return true
		}
	}
	text := msg.Text
	if text == "" {
		text = msg.Caption
	}
	if text == "" {
		return false
	}
	if botUsername != "" && strings.Contains(strings.ToLower(text), "@"+strings.ToLower(botUsername)) {
		return true
	}
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "/") {
		cmdToken := strings.Fields(trimmed)[0]
		if _, target, hasAt := strings.Cut(cmdToken, "@"); hasAt {
			return botUsername != "" && strings.EqualFold(target, botUsername)
		}
		return true
	}
	entities := msg.Entities
	if len(entities) == 0 {
		entities = msg.CaptionEntities
	}
	for _, ent := range entities {
		if ent.Type == "bot_command" && ent.Offset == 0 {
			return true
		}
	}
	return false
}

// StripBotMention 去除群内触发机器人的 @bot_username 标记，保留用户实际提问正文。
func StripBotMention(text, botUsername string) string {
	if botUsername == "" || strings.TrimSpace(text) == "" {
		return text
	}
	target := "@" + strings.ToLower(botUsername)
	lower := strings.ToLower(text)
	var b strings.Builder
	i := 0
	for i < len(text) {
		idx := strings.Index(lower[i:], target)
		if idx < 0 {
			b.WriteString(text[i:])
			break
		}
		pos := i + idx
		end := pos + len(target)
		// 仅匹配完整用户名边界，避免误删 @bot_other 的前缀。
		if end < len(text) && (text[end] == '_' || (text[end] >= 'a' && text[end] <= 'z') || (text[end] >= 'A' && text[end] <= 'Z') || (text[end] >= '0' && text[end] <= '9')) {
			b.WriteString(text[i:end])
			i = end
			continue
		}
		b.WriteString(text[i:pos])
		i = end
	}
	return strings.TrimSpace(b.String())
}
