package imsg

import (
	"context"
	"strings"
	"time"
)

// Chat is imsg's chat object, from chats.list.
type Chat struct {
	ID           int64    `json:"id"`
	GUID         string   `json:"guid"`
	Identifier   string   `json:"identifier"`
	Name         string   `json:"name"`
	DisplayName  string   `json:"display_name"`
	ContactName  string   `json:"contact_name"`
	IsGroup      bool     `json:"is_group"`
	Participants []string `json:"participants"`
	AccountID    string   `json:"account_id"`
	LastHandle   string   `json:"last_addressed_handle"`
	// LastMessage and Unread are set by chats.list only.
	LastMessage time.Time `json:"last_message_at"`
	Unread      int       `json:"unread_count"`
}

// Message is imsg's message object, from history and watch.
type Message struct {
	ID           int64        `json:"id"`
	GUID         string       `json:"guid"`
	ChatID       int64        `json:"chat_id"`
	ChatGUID     string       `json:"chat_guid"`
	ChatName     string       `json:"chat_name"`
	ChatIdent    string       `json:"chat_identifier"`
	Participants []string     `json:"participants"`
	IsGroup      bool         `json:"is_group"`
	Sender       string       `json:"sender"`
	SenderName   string       `json:"sender_name"`
	IsFromMe     bool         `json:"is_from_me"`
	Text         string       `json:"text"`
	CreatedAt    time.Time    `json:"created_at"`
	ReplyToGUID  string       `json:"reply_to_guid"`
	Attachments  []Attachment `json:"attachments"`
	// BalloonBundleID names the iMessage app that made the message, such as a link preview.
	BalloonBundleID string `json:"balloon_bundle_id"`
	// Type is "edited" or "unsent" for a mutation of an earlier row, empty for a new row.
	Type string `json:"type"`
	// ItemType is chat.db's kind of row: 0 for a message, 1 to 3 for a change to a group.
	ItemType int `json:"item_type"`

	IsReaction    bool   `json:"is_reaction"`
	ReactionType  string `json:"reaction_type"`
	ReactionEmoji string `json:"reaction_emoji"`
	IsReactionAdd bool   `json:"is_reaction_add"`
	ReactedTo     string `json:"reacted_to_guid"`
}

// Attachment is a file on a message.
type Attachment struct {
	TransferName  string `json:"transfer_name"`
	MIMEType      string `json:"mime_type"`
	TotalBytes    int64  `json:"total_bytes"`
	Missing       bool   `json:"missing"`
	OriginalPath  string `json:"original_path"`
	ConvertedPath string `json:"converted_path"`
	ConvertedMIME string `json:"converted_mime_type"`
	IsSticker     bool   `json:"is_sticker"`
}

// Subscription notification methods. All but "message" and "bridge.event" end their
// subscription.
const (
	NotifyMessage        = "message"
	NotifyOverflow       = "watch.overflow"
	NotifyError          = "error"
	NotifyBridgeEvent    = "bridge.event"
	NotifyBridgeOverflow = "bridge.events.overflow"
	NotifyBridgeError    = "bridge.events.error"
)

// BridgeEventNotification is the params of a "bridge.event" notification.
type BridgeEventNotification struct {
	Subscription int64 `json:"subscription"`
	Event        struct {
		Event string `json:"event"`
		Data  struct {
			ChatGUID string `json:"chatGuid"`
		} `json:"data"`
	} `json:"event"`
}

// MessageNotification is the params of a watch "message" notification.
type MessageNotification struct {
	Subscription int64   `json:"subscription"`
	Message      Message `json:"message"`
}

// OverflowNotification is the params of the terminal "watch.overflow" notification.
type OverflowNotification struct {
	Subscription     int64 `json:"subscription"`
	ResumeAfterRowID int64 `json:"resume_after_rowid"`
}

// ErrorNotification is the params of a terminal "error" or "bridge.events.error" notification.
type ErrorNotification struct {
	Subscription int64 `json:"subscription"`
	Error        struct {
		Message string `json:"message"`
	} `json:"error"`
}

// ChatsList returns the most recently active chats, or only those with unread messages.
func (c *Client) ChatsList(ctx context.Context, limit int, unreadOnly bool) ([]Chat, error) {
	var result struct {
		Chats []Chat `json:"chats"`
	}
	err := c.Call(ctx, "chats.list", map[string]any{"limit": limit, "unread_only": unreadOnly}, &result)
	return result.Chats, err
}

// ChatsCreate creates an iMessage chat with the given addresses, without sending anything. imsg
// refuses an address that isn't on iMessage.
func (c *Client) ChatsCreate(ctx context.Context, addresses []string) error {
	return c.Call(ctx, "chats.create", map[string]any{"addresses": addresses}, nil)
}

// HandlesCheck asks Apple whether an address is on iMessage. Its IDS status is 1 when it is, 2 when
// it isn't, and anything else when Apple couldn't say.
func (c *Client) HandlesCheck(ctx context.Context, address string) (idStatus int, err error) {
	var result struct {
		IDStatus int `json:"id_status"`
	}
	err = c.Call(ctx, "handles.check", map[string]any{"address": address}, &result)
	return result.IDStatus, err
}

// SendSMS sends text to an address through Messages' SMS account, which sends it over RCS when
// the recipient has it, and returns its GUID if Messages recorded it in time. imsg scripts
// Messages for this, the one way to start a chat with someone not on iMessage, so the process
// macOS holds responsible for imsg needs the Automation permission for Messages.
func (c *Client) SendSMS(ctx context.Context, address, text string) (string, error) {
	var result struct {
		GUID string `json:"guid"`
	}
	err := c.Call(ctx, "send", map[string]any{"to": address, "text": text, "service": "sms"}, &result)
	return result.GUID, err
}

// withChat names a chat in a send's params by its GUID, or by its identifier, an address, which
// also finds a chat chat.db has no row for yet.
func withChat(chat string, params map[string]any) map[string]any {
	key := "chat_guid"
	if !strings.Contains(chat, ";") {
		key = "chat_identifier"
	}
	params[key] = chat
	return params
}

// MessagesAfter returns up to limit messages after a row, across all chats in row order, and the
// cursor to continue from, which can be past the last message returned.
func (c *Client) MessagesAfter(ctx context.Context, sinceRowID int64, limit int) (messages []Message, next int64, more bool, err error) {
	var result struct {
		Messages []Message `json:"messages"`
		Next     int64     `json:"next_rowid"`
		More     bool      `json:"has_more"`
	}
	err = c.Call(ctx, "messages.after", map[string]any{"since_rowid": sinceRowID, "limit": limit}, &result)
	return result.Messages, result.Next, result.More, err
}

// History returns a chat's newest messages, newest first, by the chat's row ID. A non-zero start
// or end bounds them by time; withFiles adds attachments, converted to formats anything can show.
func (c *Client) History(ctx context.Context, chatID int64, limit int, start, end time.Time, withFiles bool) ([]Message, error) {
	params := map[string]any{"chat_id": chatID, "limit": limit}
	if !start.IsZero() {
		params["start"] = start.Format(time.RFC3339Nano)
	}
	if !end.IsZero() {
		params["end"] = end.Format(time.RFC3339Nano)
	}
	if withFiles {
		params["attachments"] = true
		params["convert_attachments"] = true
	}
	var result struct {
		Messages []Message `json:"messages"`
	}
	err := c.Call(ctx, "messages.history", params, &result)
	return result.Messages, err
}

// ChatsGet returns one chat by row ID.
func (c *Client) ChatsGet(ctx context.Context, chatID int64) (Chat, error) {
	var chat Chat
	err := c.Call(ctx, "chats.get", map[string]any{"chat_id": chatID}, &chat)
	return chat, err
}

// WatchSubscribe streams new rows after sinceRowID (0 starts at the current tail) with their
// tapbacks, and edits and unsends of earlier rows, as notifications to the client's handler, and
// returns the subscription ID. withFiles adds attachments, converted to formats anything can show.
func (c *Client) WatchSubscribe(ctx context.Context, sinceRowID int64, withFiles bool) (int64, error) {
	var result struct {
		Subscription int64 `json:"subscription"`
	}
	err := c.Call(ctx, "watch.subscribe", map[string]any{
		"since_rowid":         sinceRowID,
		"attachments":         withFiles,
		"convert_attachments": withFiles,
		"include_reactions":   true,
		"buffer_limit":        4096,
	}, &result)
	return result.Subscription, err
}

// WatchUnsubscribe ends a watch.
func (c *Client) WatchUnsubscribe(ctx context.Context, subscription int64) error {
	return c.Call(ctx, "watch.unsubscribe", map[string]any{"subscription": subscription}, nil)
}

// BridgeEventsSubscribe streams typing events from the IMCore bridge, from now on.
func (c *Client) BridgeEventsSubscribe(ctx context.Context) (int64, error) {
	var result struct {
		Subscription int64 `json:"subscription"`
	}
	err := c.Call(ctx, "bridge.events.subscribe", map[string]any{}, &result)
	return result.Subscription, err
}

// Typing shows or clears this account's typing indicator in a chat.
func (c *Client) Typing(ctx context.Context, chatGUID string, typing bool) error {
	return c.Call(ctx, "typing", map[string]any{"chat_guid": chatGUID, "typing": typing}, nil)
}

// SendTracked sends text to a chat with a caller-chosen UUID, which imsg uses as the message GUID
// in Apple's uppercase form. Its error is RetryUnsafe when Messages may have sent the text anyway.
func (c *Client) SendTracked(ctx context.Context, chatGUID, attemptID, text, replyTo string) error {
	params := withChat(chatGUID, map[string]any{"text": text, "attempt_id": attemptID})
	if replyTo != "" {
		params["reply_to"] = replyTo
	}
	return c.Call(ctx, "send.tracked", params, nil)
}

// Read marks every message in a chat read, which sends a read receipt when the chat has them on.
func (c *Client) Read(ctx context.Context, chatGUID string) error {
	return c.Call(ctx, "read", map[string]any{"chat_guid": chatGUID}, nil)
}

// ChatsDelete moves a chat and its messages to Recently Deleted in Messages.
func (c *Client) ChatsDelete(ctx context.Context, chatGUID string) error {
	return c.Call(ctx, "chats.delete", map[string]any{"chat_guid": chatGUID}, nil)
}

// SendAttachment sends a file to a chat, as a voice message when audio is set, and returns the
// new message's GUID.
func (c *Client) SendAttachment(ctx context.Context, chatGUID, path, replyTo string, audio bool) (string, error) {
	params := withChat(chatGUID, map[string]any{"file": path, "audio": audio})
	if replyTo != "" {
		params["reply_to"] = replyTo
	}
	var result struct {
		GUID string `json:"guid"`
	}
	err := c.Call(ctx, "send.attachment", params, &result)
	return result.GUID, err
}

// Tapback adds or removes a tapback: love, like, dislike, laugh, emphasis, question, or an emoji.
func (c *Client) Tapback(ctx context.Context, chatGUID, messageGUID, reaction string, remove bool) error {
	return c.Call(ctx, "tapback", map[string]any{
		"chat_guid": chatGUID, "message_guid": messageGUID, "reaction": reaction, "remove": remove,
	}, nil)
}

// Edit replaces a sent message's text.
func (c *Client) Edit(ctx context.Context, chatGUID, messageGUID, text string) error {
	return c.Call(ctx, "message.edit", map[string]any{"chat_guid": chatGUID, "message_guid": messageGUID, "text": text}, nil)
}

// Unsend retracts a sent message for everyone.
func (c *Client) Unsend(ctx context.Context, chatGUID, messageGUID string) error {
	return c.Call(ctx, "message.unsend", map[string]any{"chat_guid": chatGUID, "message_guid": messageGUID}, nil)
}
