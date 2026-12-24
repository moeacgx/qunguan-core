package tg

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"qunguan/internal/model"
)

type User struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

func (u User) Model() model.User {
	return model.User{ID: u.ID, FirstName: u.FirstName, LastName: u.LastName, Username: u.Username, IsBot: u.IsBot}
}

type Chat struct {
	ID          int64              `json:"id"`
	Type        string             `json:"type"`
	Title       string             `json:"title"`
	Username    string             `json:"username"`
	Bio         string             `json:"bio"`
	Photo       *ChatPhoto         `json:"photo"`
	Permissions *model.Permissions `json:"permissions"`
}

type ChatPhoto struct {
	SmallFileID string `json:"small_file_id"`
	BigFileID   string `json:"big_file_id"`
}

type ChatMember struct {
	Status                string `json:"status"`
	User                  User   `json:"user"`
	CanManageChat         bool   `json:"can_manage_chat"`
	CanDeleteMessages     bool   `json:"can_delete_messages"`
	CanRestrictMembers    bool   `json:"can_restrict_members"`
	CanInviteUsers        bool   `json:"can_invite_users"`
	CanPinMessages        bool   `json:"can_pin_messages"`
	CanChangeInfo         bool   `json:"can_change_info"`
	CanPromoteMembers     bool   `json:"can_promote_members"`
	CanPostMessages       bool   `json:"can_post_messages"`
	CanEditMessages       bool   `json:"can_edit_messages"`
	CanSendMessages       bool   `json:"can_send_messages"`
	CanSendAudios         bool   `json:"can_send_audios"`
	CanSendDocuments      bool   `json:"can_send_documents"`
	CanSendPhotos         bool   `json:"can_send_photos"`
	CanSendVideos         bool   `json:"can_send_videos"`
	CanSendVideoNotes     bool   `json:"can_send_video_notes"`
	CanSendVoiceNotes     bool   `json:"can_send_voice_notes"`
	CanSendPolls          bool   `json:"can_send_polls"`
	CanSendOtherMessages  bool   `json:"can_send_other_messages"`
	CanAddWebPagePreviews bool   `json:"can_add_web_page_previews"`
	UntilDate             int64  `json:"until_date"`
	IsMember              *bool  `json:"is_member"`
	CanManageTopics       bool   `json:"can_manage_topics"`
	CanEditTag            bool   `json:"can_edit_tag"`
	CanReactToMessages    bool   `json:"can_react_to_messages"`
}

func (m ChatMember) Flags() model.AdminFlags {
	if m.Status == "creator" {
		return model.AdminFlags{
			CanManageChat: true, CanDeleteMessages: true, CanRestrictMembers: true,
			CanInviteUsers: true, CanPinMessages: true, CanChangeInfo: true,
			CanPromoteMembers: true, CanPostMessages: true, CanEditMessages: true,
		}
	}
	return model.AdminFlags{
		CanManageChat: m.CanManageChat, CanDeleteMessages: m.CanDeleteMessages,
		CanRestrictMembers: m.CanRestrictMembers, CanInviteUsers: m.CanInviteUsers,
		CanPinMessages: m.CanPinMessages, CanChangeInfo: m.CanChangeInfo,
		CanPromoteMembers: m.CanPromoteMembers, CanPostMessages: m.CanPostMessages,
		CanEditMessages: m.CanEditMessages,
	}
}

func (m ChatMember) IsManager() bool {
	return m.Status == "administrator" || m.Status == "creator"
}

type MediaFile struct {
	UniqueID string `json:"file_unique_id"`
}

type Message struct {
	LeftChatMember  *User      `json:"left_chat_member,omitempty"`
	BoostAdded      *struct{}  `json:"boost_added,omitempty"`
	PinnedMessage   *struct{}  `json:"pinned_message,omitempty"`
	NewChatPhoto    []struct{} `json:"new_chat_photo,omitempty"`
	DeleteChatPhoto bool       `json:"delete_chat_photo,omitempty"`
	NewChatTitle    string     `json:"new_chat_title,omitempty"`
	ForwardOrigin   *struct {
		Type string `json:"type"`
	} `json:"forward_origin"`
	ExternalReply    *struct{}       `json:"external_reply"`
	RichMessage      *struct{}       `json:"rich_message"`
	AutomaticForward bool            `json:"is_automatic_forward"`
	CaptionEntities  []MessageEntity `json:"caption_entities"`
	Photo            []MediaFile     `json:"photo,omitempty"`
	Sticker          *struct {
		Type string `json:"type"`
	} `json:"sticker,omitempty"`
	Video          *MediaFile      `json:"video,omitempty"`
	Animation      *struct{}       `json:"animation,omitempty"`
	Audio          *struct{}       `json:"audio,omitempty"`
	Voice          *struct{}       `json:"voice,omitempty"`
	VideoNote      *struct{}       `json:"video_note,omitempty"`
	Document       *MediaFile      `json:"document,omitempty"`
	Poll           *struct{}       `json:"poll,omitempty"`
	Contact        *struct{}       `json:"contact,omitempty"`
	Location       *struct{}       `json:"location,omitempty"`
	MessageID      int             `json:"message_id"`
	From           *User           `json:"from"`
	ViaBot         *User           `json:"via_bot,omitempty"`
	ReplyMarkup    *InlineKeyboard `json:"reply_markup,omitempty"`
	Chat           Chat            `json:"chat"`
	Date           int64           `json:"date"`
	EditDate       int64           `json:"edit_date,omitempty"`
	Text           string          `json:"text"`
	Caption        string          `json:"caption"`
	ReplyToMessage *Message        `json:"reply_to_message"`
	NewChatMembers []User          `json:"new_chat_members"`
	Entities       []MessageEntity `json:"entities"`
	SenderChat     *Chat           `json:"sender_chat"`
}

// 仅判断成员发送的内容，跳过入群、置顶等系统事件。
func (m *Message) HasMedia() bool {
	return len(m.Photo) > 0 || m.Sticker != nil || m.Video != nil || m.Animation != nil ||
		m.Audio != nil || m.Voice != nil || m.VideoNote != nil || m.Document != nil ||
		m.Poll != nil || m.Contact != nil || m.Location != nil
}

type MessageEntity struct {
	URL    string `json:"url,omitempty"`
	Type   string `json:"type"`
	Offset int    `json:"offset"`
	Length int    `json:"length"`
}

type WebAppInfo struct {
	URL string `json:"url"`
}

type InlineButton struct {
	WebApp       *WebAppInfo `json:"web_app,omitempty"`
	Text         string      `json:"text"`
	CallbackData string      `json:"callback_data,omitempty"`
	URL          string      `json:"url,omitempty"`
}

type InlineKeyboard struct {
	InlineKeyboard [][]InlineButton `json:"inline_keyboard"`
}

type CallbackQuery struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Message *Message `json:"message"`
	Data    string   `json:"data"`
}

type ChatMemberUpdated struct {
	InviteLink *struct {
		Creator User `json:"creator"`
	} `json:"invite_link"`
	ViaJoinRequest          bool       `json:"via_join_request"`
	ViaChatFolderInviteLink bool       `json:"via_chat_folder_invite_link"`
	Chat                    Chat       `json:"chat"`
	From                    User       `json:"from"`
	Date                    int64      `json:"date"`
	OldChatMember           ChatMember `json:"old_chat_member"`
	NewChatMember           ChatMember `json:"new_chat_member"`
}

// ChatJoinRequest is Telegram's chat_join_request update: someone asked to join
// a chat that approves requests. Bio is optional and often absent; From carries
// no bio of its own.
type ChatJoinRequest struct {
	Chat       Chat   `json:"chat"`
	From       User   `json:"from"`
	UserChatID int64  `json:"user_chat_id"`
	Date       int64  `json:"date"`
	Bio        string `json:"bio"`
}

// JoinRequestAPI is the optional write side of join requests. The real client
// implements it; code asserts for it so a client without it simply cannot decline.
type JoinRequestAPI interface {
	DeclineChatJoinRequest(ctx context.Context, chatID, userID int64) error
}

type BotCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

// CommandMenuAPI 按作用域同步 Bot 命令菜单，避免旧的默认命令出现在群聊中。
type CommandMenuAPI interface {
	SetCommands(ctx context.Context, scope, language string, commands []BotCommand) error
	DeleteCommands(ctx context.Context, scope, language string) error
}

type Update struct {
	EditedMessage   *Message           `json:"edited_message"`
	UpdateID        int64              `json:"update_id"`
	Message         *Message           `json:"message"`
	ChannelPost     *Message           `json:"channel_post"`
	CallbackQuery   *CallbackQuery     `json:"callback_query"`
	MyChatMember    *ChatMemberUpdated `json:"my_chat_member"`
	ChatMember      *ChatMemberUpdated `json:"chat_member"`
	ChatJoinRequest *ChatJoinRequest   `json:"chat_join_request"`
}

type API interface {
	GetMe(ctx context.Context) (User, error)
	GetChat(ctx context.Context, chatID int64) (Chat, error)
	GetChatMember(ctx context.Context, chatID, userID int64) (ChatMember, error)
	GetChatAdministrators(ctx context.Context, chatID int64) ([]ChatMember, error)
	SendMessage(ctx context.Context, chatID int64, text string, kb *InlineKeyboard) (Message, error)
	EditMessageText(ctx context.Context, chatID int64, messageID int, text string, kb *InlineKeyboard) (Message, error)
	AnswerCallbackQuery(ctx context.Context, id, text string, alert bool) error
	SendPhoto(ctx context.Context, chatID int64, png []byte, caption string, kb *InlineKeyboard) (Message, error)
	RestrictChatMember(ctx context.Context, chatID, userID int64, perms model.Permissions, until int64) error
	LiftChatMemberRestrictions(ctx context.Context, chatID, userID int64) error
	BanChatMember(ctx context.Context, chatID, userID int64) error
	UnbanChatMember(ctx context.Context, chatID, userID int64) error
	DeleteMessage(ctx context.Context, chatID int64, messageID int) error
	SetChatPermissions(ctx context.Context, chatID int64, perms model.Permissions) error
	GetUpdates(ctx context.Context, offset int64, timeoutSec int) ([]Update, error)
}

type Client struct {
	base  string
	token string
	http  *http.Client
	mu    sync.RWMutex
}

func New(apiBase, token string) *Client {
	return &Client{
		base:  strings.TrimRight(apiBase, "/"),
		token: token,
		http:  &http.Client{Timeout: 0},
	}
}

// SetToken atomically updates the bot token (for token rotation)
func (c *Client) SetToken(newToken string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.token = newToken
}

func (c *Client) endpoint(method string) string {
	c.mu.RLock()
	token := c.token
	c.mu.RUnlock()
	return c.base + "/bot" + token + "/" + method
}

type apiError struct {
	Method      string
	Code        int
	NotModified bool
}

func (e *apiError) Error() string {
	return fmt.Sprintf("telegram %s bot_api (status %d)", e.Method, e.Code)
}

type clientError struct {
	Method   string
	Category string
	Status   int
}

func (e *clientError) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("telegram %s %s (status %d)", e.Method, e.Category, e.Status)
	}
	return fmt.Sprintf("telegram %s %s", e.Method, e.Category)
}

func ClassifyError(err error) (string, int) {
	switch e := err.(type) {
	case *apiError:
		return "bot_api", e.Code
	case *clientError:
		return e.Category, e.Status
	default:
		return "internal", 0
	}
}

func IsMessageNotModified(err error) bool {
	apiErr, ok := err.(*apiError)
	return ok && apiErr.NotModified
}

func (c *Client) call(ctx context.Context, method string, payload any, out any) error {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return &clientError{Method: method, Category: "request_encode"}
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint(method), body)
	if err != nil {
		return &clientError{Method: method, Category: "request_build"}
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return &clientError{Method: method, Category: "transport"}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return &clientError{Method: method, Category: "response_read", Status: resp.StatusCode}
	}
	var wrap struct {
		OK          bool            `json:"ok"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
		Result      json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return &clientError{Method: method, Category: "response_decode", Status: resp.StatusCode}
	}
	if !wrap.OK {
		return &apiError{
			Method: method, Code: wrap.ErrorCode,
			NotModified: strings.Contains(strings.ToLower(wrap.Description), "message is not modified"),
		}
	}
	if out != nil && len(wrap.Result) > 0 && string(wrap.Result) != "null" {
		if err := json.Unmarshal(wrap.Result, out); err != nil {
			return &clientError{Method: method, Category: "response_payload", Status: resp.StatusCode}
		}
	}
	return nil
}

func (c *Client) GetMe(ctx context.Context) (User, error) {
	var u User
	err := c.call(ctx, "getMe", map[string]any{}, &u)
	return u, err
}

func (c *Client) SetCommands(ctx context.Context, scope, language string, commands []BotCommand) error {
	return c.call(ctx, "setMyCommands", map[string]any{
		"scope":         map[string]string{"type": scope},
		"language_code": language, "commands": commands,
	}, nil)
}

func (c *Client) DeleteCommands(ctx context.Context, scope, language string) error {
	return c.call(ctx, "deleteMyCommands", map[string]any{
		"scope":         map[string]string{"type": scope},
		"language_code": language,
	}, nil)
}

type ProfilePhotoAPI interface {
	HasProfilePhoto(ctx context.Context, userID int64) (bool, error)
}

type MemberCountAPI interface {
	GetChatMemberCount(ctx context.Context, chatID int64) (int, error)
}

// ChatAvatarAPI 是可选能力，轻量测试客户端可以继续只实现基础 Bot API。
type ChatAvatarAPI interface {
	GetChatAvatar(ctx context.Context, chatID int64) ([]byte, error)
}

func (c *Client) GetChatMemberCount(ctx context.Context, chatID int64) (int, error) {
	var count *int
	if err := c.call(ctx, "getChatMemberCount", map[string]any{"chat_id": chatID}, &count); err != nil {
		return 0, err
	}
	if count == nil || *count < 0 {
		return 0, &clientError{Method: "getChatMemberCount", Category: "response_payload"}
	}
	return *count, nil
}

func (c *Client) HasProfilePhoto(ctx context.Context, userID int64) (bool, error) {
	var result struct {
		Count *int `json:"total_count"`
	}
	if err := c.call(ctx, "getUserProfilePhotos", map[string]any{"user_id": userID, "limit": 1}, &result); err != nil {
		return false, err
	}
	// 空响应或缺字段无法证明成员没有头像。
	if result.Count == nil || *result.Count < 0 {
		return false, &clientError{Method: "getUserProfilePhotos", Category: "response_payload"}
	}
	return *result.Count > 0, nil
}

func (c *Client) GetChat(ctx context.Context, chatID int64) (Chat, error) {
	var ch Chat
	err := c.call(ctx, "getChat", map[string]any{"chat_id": chatID}, &ch)
	return ch, err
}

type File struct {
	FilePath string `json:"file_path"`
}

func (c *Client) GetFile(ctx context.Context, fileID string) (File, error) {
	var file File
	err := c.call(ctx, "getFile", map[string]any{"file_id": fileID}, &file)
	return file, err
}

func (c *Client) downloadFile(ctx context.Context, filePath string) ([]byte, error) {
	c.mu.RLock()
	token := c.token
	c.mu.RUnlock()
	url := c.base + "/file/bot" + token + "/" + strings.TrimLeft(filePath, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, &clientError{Method: "downloadFile", Category: "request_build"}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, &clientError{Method: "downloadFile", Category: "transport"}
	}
	defer resp.Body.Close()
	const maxAvatarBytes = 4 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAvatarBytes+1))
	if err != nil {
		return nil, &clientError{Method: "downloadFile", Category: "response_read", Status: resp.StatusCode}
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, &clientError{Method: "downloadFile", Category: "http_status", Status: resp.StatusCode}
	}
	if len(raw) > maxAvatarBytes {
		return nil, &clientError{Method: "downloadFile", Category: "response_too_large", Status: resp.StatusCode}
	}
	return raw, nil
}

func (c *Client) GetChatAvatar(ctx context.Context, chatID int64) ([]byte, error) {
	chat, err := c.GetChat(ctx, chatID)
	if err != nil || chat.Photo == nil {
		return nil, err
	}
	fileID := chat.Photo.BigFileID
	if fileID == "" {
		fileID = chat.Photo.SmallFileID
	}
	if fileID == "" {
		return nil, nil
	}
	file, err := c.GetFile(ctx, fileID)
	if err != nil {
		return nil, err
	}
	if file.FilePath == "" {
		return nil, &clientError{Method: "getFile", Category: "response_payload"}
	}
	return c.downloadFile(ctx, file.FilePath)
}

func (c *Client) GetChatMember(ctx context.Context, chatID, userID int64) (ChatMember, error) {
	var m ChatMember
	err := c.call(ctx, "getChatMember", map[string]any{"chat_id": chatID, "user_id": userID}, &m)
	return m, err
}

func (c *Client) GetChatAdministrators(ctx context.Context, chatID int64) ([]ChatMember, error) {
	var m []ChatMember
	err := c.call(ctx, "getChatAdministrators", map[string]any{"chat_id": chatID}, &m)
	return m, err
}

func markup(kb *InlineKeyboard) any {
	if kb == nil {
		return nil
	}
	return kb
}

func (c *Client) SendMessage(ctx context.Context, chatID int64, text string, kb *InlineKeyboard) (Message, error) {
	payload := map[string]any{
		"chat_id": chatID, "text": text, "parse_mode": "HTML", "disable_web_page_preview": true,
	}
	if kb != nil {
		payload["reply_markup"] = markup(kb)
	}
	var m Message
	err := c.call(ctx, "sendMessage", payload, &m)
	return m, err
}

func (c *Client) EditMessageText(ctx context.Context, chatID int64, messageID int, text string, kb *InlineKeyboard) (Message, error) {
	payload := map[string]any{
		"chat_id": chatID, "message_id": messageID, "text": text, "parse_mode": "HTML", "disable_web_page_preview": true,
	}
	if kb != nil {
		payload["reply_markup"] = markup(kb)
	}
	var m Message
	err := c.call(ctx, "editMessageText", payload, &m)
	if err != nil && IsMessageNotModified(err) {
		return Message{MessageID: messageID}, nil
	}
	return m, err
}

func (c *Client) AnswerCallbackQuery(ctx context.Context, id, text string, alert bool) error {
	return c.call(ctx, "answerCallbackQuery", map[string]any{
		"callback_query_id": id, "text": text, "show_alert": alert,
	}, nil)
}

func (c *Client) SendPhoto(ctx context.Context, chatID int64, png []byte, caption string, kb *InlineKeyboard) (Message, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, field := range [][2]string{
		{"chat_id", strconv.FormatInt(chatID, 10)},
		{"caption", caption},
		{"parse_mode", "HTML"},
	} {
		if err := w.WriteField(field[0], field[1]); err != nil {
			return Message{}, &clientError{Method: "sendPhoto", Category: "request_encode"}
		}
	}
	if kb != nil {
		b, err := json.Marshal(kb)
		if err != nil {
			return Message{}, &clientError{Method: "sendPhoto", Category: "request_encode"}
		}
		if err := w.WriteField("reply_markup", string(b)); err != nil {
			return Message{}, &clientError{Method: "sendPhoto", Category: "request_encode"}
		}
	}
	part, err := w.CreateFormFile("photo", "captcha.png")
	if err != nil {
		return Message{}, &clientError{Method: "sendPhoto", Category: "request_encode"}
	}
	if _, err := part.Write(png); err != nil {
		return Message{}, &clientError{Method: "sendPhoto", Category: "request_encode"}
	}
	if err := w.Close(); err != nil {
		return Message{}, &clientError{Method: "sendPhoto", Category: "request_encode"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint("sendPhoto"), &buf)
	if err != nil {
		return Message{}, &clientError{Method: "sendPhoto", Category: "request_build"}
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := c.http.Do(req)
	if err != nil {
		return Message{}, &clientError{Method: "sendPhoto", Category: "transport"}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return Message{}, &clientError{Method: "sendPhoto", Category: "response_read", Status: resp.StatusCode}
	}
	var wrap struct {
		OK          bool            `json:"ok"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
		Result      json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return Message{}, &clientError{Method: "sendPhoto", Category: "response_decode", Status: resp.StatusCode}
	}
	if !wrap.OK {
		return Message{}, &apiError{Method: "sendPhoto", Code: wrap.ErrorCode}
	}
	var message Message
	if err := json.Unmarshal(wrap.Result, &message); err != nil {
		return Message{}, &clientError{Method: "sendPhoto", Category: "response_payload", Status: resp.StatusCode}
	}
	return message, nil
}

func (c *Client) RestrictChatMember(ctx context.Context, chatID, userID int64, perms model.Permissions, until int64) error {
	payload := map[string]any{
		"chat_id": chatID, "user_id": userID, "permissions": perms,
		"use_independent_chat_permissions": true,
	}
	if until > 0 {
		payload["until_date"] = until
	}
	return c.call(ctx, "restrictChatMember", payload, nil)
}

// Telegram 要求所有权限都为 true 才会移除个人例外。群默认权限可能包含 false。
func (c *Client) LiftChatMemberRestrictions(ctx context.Context, chatID, userID int64) error {
	return c.call(ctx, "restrictChatMember", map[string]any{
		"chat_id": chatID, "user_id": userID, "use_independent_chat_permissions": true,
		"permissions": map[string]bool{
			"can_send_messages": true, "can_send_audios": true, "can_send_documents": true,
			"can_send_photos": true, "can_send_videos": true, "can_send_video_notes": true,
			"can_send_voice_notes": true, "can_send_polls": true, "can_send_other_messages": true,
			"can_add_web_page_previews": true, "can_react_to_messages": true, "can_edit_tag": true,
			"can_change_info": true, "can_invite_users": true, "can_pin_messages": true, "can_manage_topics": true,
		},
	}, nil)
}

func (c *Client) BanChatMember(ctx context.Context, chatID, userID int64) error {
	return c.call(ctx, "banChatMember", map[string]any{
		"chat_id": chatID, "user_id": userID, "revoke_messages": true,
	}, nil)
}

func (c *Client) UnbanChatMember(ctx context.Context, chatID, userID int64) error {
	return c.call(ctx, "unbanChatMember", map[string]any{
		"chat_id": chatID, "user_id": userID, "only_if_banned": true,
	}, nil)
}

func (c *Client) DeclineChatJoinRequest(ctx context.Context, chatID, userID int64) error {
	return c.call(ctx, "declineChatJoinRequest", map[string]any{"chat_id": chatID, "user_id": userID}, nil)
}

type PinAPI interface {
	PinChatMessage(context.Context, int64, int) error
}

// BatchDeleteAPI 是 Telegram Bot API 7.0+ 的批量删消息可选接口，单次最多 100 条。
type BatchDeleteAPI interface {
	DeleteMessages(ctx context.Context, chatID int64, messageIDs []int) error
}

func (c *Client) UnpinChatMessage(ctx context.Context, chatID int64, mid int) error {
	return c.call(ctx, "unpinChatMessage", map[string]any{"chat_id": chatID, "message_id": mid}, nil)
}

func (c *Client) PinChatMessage(ctx context.Context, chatID int64, mid int) error {
	return c.call(ctx, "pinChatMessage", map[string]any{"chat_id": chatID, "message_id": mid, "disable_notification": true}, nil)
}

func (c *Client) DeleteMessage(ctx context.Context, chatID int64, messageID int) error {
	return c.call(ctx, "deleteMessage", map[string]any{"chat_id": chatID, "message_id": messageID}, nil)
}

func (c *Client) DeleteMessages(ctx context.Context, chatID int64, messageIDs []int) error {
	return c.call(ctx, "deleteMessages", map[string]any{
		"chat_id": chatID, "message_ids": messageIDs,
	}, nil)
}

func (c *Client) SetChatPermissions(ctx context.Context, chatID int64, perms model.Permissions) error {
	return c.call(ctx, "setChatPermissions", map[string]any{
		"chat_id": chatID, "permissions": perms, "use_independent_chat_permissions": true,
	}, nil)
}

func (c *Client) GetUpdates(ctx context.Context, offset int64, timeoutSec int) ([]Update, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec+8)*time.Second)
	defer cancel()
	var out []Update
	err := c.call(ctx, "getUpdates", map[string]any{
		"offset": offset, "timeout": timeoutSec,
		"allowed_updates": []string{"message", "edited_message", "channel_post", "callback_query", "my_chat_member", "chat_member", "chat_join_request"},
	}, &out)
	return out, err
}

var _ API = (*Client)(nil)
var _ JoinRequestAPI = (*Client)(nil)
var _ BatchDeleteAPI = (*Client)(nil)

func (c *Client) ApproveChatJoinRequest(ctx context.Context, chatID, userID int64) error {
	return c.call(ctx, "approveChatJoinRequest", map[string]any{"chat_id": chatID, "user_id": userID}, nil)
}
