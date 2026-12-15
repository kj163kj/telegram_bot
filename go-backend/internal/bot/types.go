package bot

import "encoding/json"

type Update struct {
	ID              int64            `json:"update_id"`
	Message         *Message         `json:"message"`
	ChannelPost     *Message         `json:"channel_post"`
	EditedMessage   *Message         `json:"edited_message"`
	CallbackQuery   *CallbackQuery   `json:"callback_query"`
	ChatJoinRequest *ChatJoinRequest `json:"chat_join_request"`
	ChatMember      *ChatMemberEvent `json:"chat_member"`
	MyChatMember    *ChatMemberEvent `json:"my_chat_member"`
}

type User struct {
	ID           int64  `json:"id"`
	IsBot        bool   `json:"is_bot"`
	FirstName    string `json:"first_name"`
	LastName     string `json:"last_name"`
	Username     string `json:"username"`
	LanguageCode string `json:"language_code"`
}

func (u User) Name() string {
	if u.Username != "" {
		return "@" + u.Username
	}
	name := u.FirstName
	if u.LastName != "" {
		if name != "" {
			name += " "
		}
		name += u.LastName
	}
	if name == "" {
		return "用户"
	}
	return name
}

type Chat struct {
	ID        int64  `json:"id"`
	Type      string `json:"type"`
	Title     string `json:"title"`
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
}

type Entity struct {
	Type   string `json:"type"`
	Offset int    `json:"offset"`
	Length int    `json:"length"`
	URL    string `json:"url"`
}

type Message struct {
	MessageID int64 `json:"message_id"`
	From      *User `json:"from"`

	IsAutomaticForward bool `json:"is_automatic_forward"`

	SenderChat        *Chat           `json:"sender_chat"`
	Chat              Chat            `json:"chat"`
	Date              int64           `json:"date"`
	EditDate          int64           `json:"edit_date"`
	MessageThreadID   int64           `json:"message_thread_id"`
	ViaBot            *User           `json:"via_bot"`
	ForwardOrigin     json.RawMessage `json:"forward_origin"`
	MigrateToChatID   int64           `json:"migrate_to_chat_id"`
	MigrateFromChatID int64           `json:"migrate_from_chat_id"`
	Text              string          `json:"text"`
	Caption           string          `json:"caption"`
	Entities          []Entity        `json:"entities"`
	CaptionEntities   []Entity        `json:"caption_entities"`
	ReplyMarkup       json.RawMessage `json:"reply_markup,omitempty"`
	ReplyToMessage    *Message        `json:"reply_to_message"`
	LeftChatMember    *User           `json:"left_chat_member"`
	NewChatMembers    []User          `json:"new_chat_members"`
	MediaGroupID      string          `json:"media_group_id"`
	Photo             json.RawMessage `json:"photo"`
	Animation         json.RawMessage `json:"animation"`
	Sticker           *Sticker        `json:"sticker"`
	Video             json.RawMessage `json:"video"`
	VideoNote         json.RawMessage `json:"video_note"`
	Voice             json.RawMessage `json:"voice"`
	Document          json.RawMessage `json:"document"`
	Audio             json.RawMessage `json:"audio"`
	Poll              json.RawMessage `json:"poll"`
	Location          json.RawMessage `json:"location"`
	Venue             json.RawMessage `json:"venue"`
	Contact           json.RawMessage `json:"contact"`
	Story             json.RawMessage `json:"story"`
	ExternalReply     json.RawMessage `json:"external_reply"`
	NewChatTitle      string          `json:"new_chat_title"`
	NewChatPhoto      json.RawMessage `json:"new_chat_photo"`
	DeleteChatPhoto   bool            `json:"delete_chat_photo"`
	PinnedMessage     *Message        `json:"pinned_message"`
}

type Sticker struct {
	PremiumAnimation json.RawMessage `json:"premium_animation"`
}

func (m *Message) Content() string {
	if m == nil {
		return ""
	}
	if m.Text != "" {
		return m.Text
	}
	return m.Caption
}

type ChatJoinRequest struct {
	Chat       Chat   `json:"chat"`
	From       User   `json:"from"`
	UserChatID int64  `json:"user_chat_id"`
	Date       int64  `json:"date"`
	Bio        string `json:"bio"`
}

type ChatMember struct {
	Status      string `json:"status"`
	User        User   `json:"user"`
	IsAnonymous bool   `json:"is_anonymous"`
	CanBeEdited bool   `json:"can_be_edited"`
	IsMember    bool   `json:"is_member"`
}

type ChatMemberEvent struct {
	Chat           Chat            `json:"chat"`
	From           User            `json:"from"`
	Date           int64           `json:"date"`
	OldChatMember  ChatMember      `json:"old_chat_member"`
	NewChatMember  ChatMember      `json:"new_chat_member"`
	InviteLink     *ChatInviteLink `json:"invite_link"`
	ViaJoinRequest bool            `json:"via_join_request"`
}

type ChatInviteLink struct {
	CreatesJoinRequest bool `json:"creates_join_request"`
}

type CallbackQuery struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Message *Message `json:"message"`
	Data    string   `json:"data"`
}

func (u Update) ChatID() int64 {
	switch {
	case u.Message != nil:
		return u.Message.Chat.ID
	case u.EditedMessage != nil:
		return u.EditedMessage.Chat.ID
	case u.ChannelPost != nil:
		return u.ChannelPost.Chat.ID
	case u.ChatJoinRequest != nil:
		return u.ChatJoinRequest.Chat.ID
	case u.ChatMember != nil:
		return u.ChatMember.Chat.ID
	case u.MyChatMember != nil:
		return u.MyChatMember.Chat.ID
	case u.CallbackQuery != nil && u.CallbackQuery.Message != nil:
		return u.CallbackQuery.Message.Chat.ID
	default:
		return 0
	}
}

func (u Update) SubjectID() int64 {
	switch {
	case u.Message != nil && u.Message.From != nil:
		return u.Message.From.ID
	case u.CallbackQuery != nil:
		return u.CallbackQuery.From.ID
	case u.ChatJoinRequest != nil:
		return u.ChatJoinRequest.From.ID
	case u.ChatMember != nil:
		return u.ChatMember.From.ID
	case u.MyChatMember != nil:
		return u.MyChatMember.From.ID
	default:
		return 0
	}
}
