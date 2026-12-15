package matrix

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/util/variationselector"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/event"

	"github.com/thurstonsand/imsgbus/internal/core"
)

func (c *Client) HandleMatrixMessage(ctx context.Context, msg *bridgev2.MatrixMessage) (*bridgev2.MatrixMessageResponse, error) {
	chatGUID, sms, err := c.target(ctx, msg.Portal)
	if err != nil {
		return nil, err
	}
	var replyGUID string
	if msg.ReplyTo != nil {
		replyGUID = string(msg.ReplyTo.ID)
	}
	switch msg.Content.MsgType {
	case event.MsgText, event.MsgNotice, event.MsgEmote:
		return c.sendText(ctx, msg, chatGUID, replyGUID, sms)
	case event.MsgImage, event.MsgVideo, event.MsgAudio, event.MsgFile:
		if sms {
			return nil, errors.New("a chat with someone not on iMessage starts with a text")
		}
		guid, err := c.sendFile(ctx, msg, chatGUID, replyGUID)
		if err != nil {
			return nil, err
		}
		return &bridgev2.MatrixMessageResponse{DB: &database.Message{
			ID:        networkid.MessageID(guid),
			SenderID:  networkid.UserID(c.login.RemoteName),
			Timestamp: time.Now(),
		}}, nil
	default:
		return nil, bridgev2.ErrUnsupportedMessageType
	}
}

// target is the chat a conversation's sends go to. A one-on-one conversation with no chat in
// Messages starts one, at the address Beeper started it at or else its other side's, and sends go
// to that address; sms says the first one starts its chat by SMS or RCS; see core.StartChat.
func (c *Client) target(ctx context.Context, portal *bridgev2.Portal) (chat string, sms bool, err error) {
	chat, err = c.core.Target(ctx, string(portal.ID))
	if !errors.Is(err, core.ErrNoChat) || portal.RoomType != database.RoomTypeDM || portal.OtherUserID == "" {
		return chat, false, err
	}
	meta, ok := portal.Metadata.(*PortalMetadata)
	if !ok {
		return "", false, fmt.Errorf("portal %s has metadata of type %T", portal.ID, portal.Metadata)
	}
	address := meta.StartAddress
	if address == "" {
		address = string(portal.OtherUserID)
	}
	onIMessage, err := c.core.StartChat(ctx, address)
	zerolog.Ctx(ctx).Info().Str("event", "chat_start").Str("address", address).Bool("imessage", onIMessage).Err(err).
		Msg("Started a chat in Messages for a first message from Beeper")
	return address, !onIMessage, err
}

// sendText sends a Matrix text and leaves it pending until Messages' row for it comes back, which
// gives the message its ID; see sends. A send Messages may have made anyway stays pending too, and
// shows as possibly undelivered if no row turns up. A first message by SMS or RCS, which Messages
// saves under a GUID of its own, matches its row by chat and text.
func (c *Client) sendText(ctx context.Context, msg *bridgev2.MatrixMessage, chatGUID, replyGUID string, sms bool) (*bridgev2.MatrixMessageResponse, error) {
	guid := core.NewMessageGUID()
	txn := networkid.TransactionID(guid)
	msg.AddPendingToSave(&database.Message{SenderID: networkid.UserID(c.login.RemoteName)}, txn, nil)
	c.sends.add(chatGUID, guid, msg.Content.Body, time.Now())
	var err error
	if sms {
		_, err = c.core.SendSMS(ctx, chatGUID, msg.Content.Body)
	} else {
		err = c.core.SendText(ctx, chatGUID, guid, msg.Content.Body, replyGUID)
	}
	if errors.Is(err, core.ErrMaybeSent) {
		zerolog.Ctx(ctx).Warn().Err(err).Str("guid", guid).Msg("Messages may have sent a text from Beeper; waiting for its row")
	} else if err != nil {
		msg.RemovePending(txn)
		c.sends.remove(guid)
		return nil, err
	}
	return &bridgev2.MatrixMessageResponse{Pending: true}, nil
}

// sendFile sends a Matrix file to a chat, then its caption as a message of its own, as Messages
// does, and returns the file's message GUID.
func (c *Client) sendFile(ctx context.Context, msg *bridgev2.MatrixMessage, chatGUID, replyGUID string) (string, error) {
	content := msg.Content
	uri := content.URL
	if content.File != nil {
		uri = content.File.URL
	}
	data, err := c.login.Bridge.Bot.DownloadMedia(ctx, uri, content.File)
	if err != nil {
		return "", fmt.Errorf("%w: %w", bridgev2.ErrMediaDownloadFailed, err)
	}
	dir, err := os.MkdirTemp("", "imsgbus-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	name := content.GetFileName()
	path := filepath.Join(dir, filepath.Base(name))
	if err = os.WriteFile(path, data, 0o600); err != nil {
		return "", err
	}
	// imsg stages its own copy for Messages, so this one can go once the send returns.
	guid, err := c.core.SendFile(ctx, chatGUID, path, replyGUID, content.MSC3245Voice != nil)
	if err != nil {
		return "", err
	}
	if caption := content.Body; content.FileName != "" && caption != content.FileName {
		captionGUID := core.NewMessageGUID()
		msg.AddPendingToIgnore(networkid.TransactionID(captionGUID))
		c.sends.add(chatGUID, captionGUID, caption, time.Now())
		if err = c.core.SendText(ctx, chatGUID, captionGUID, caption, ""); err != nil && !errors.Is(err, core.ErrMaybeSent) {
			msg.RemovePending(networkid.TransactionID(captionGUID))
			c.sends.remove(captionGUID)
			zerolog.Ctx(ctx).Err(err).Msg("Sent the file but not its caption")
		}
	}
	return guid, nil
}

// HandleMatrixReadReceipt marks the chat read once the receipt covers every message from the
// other side; see core.MarkReadThrough.
func (c *Client) HandleMatrixReadReceipt(ctx context.Context, receipt *bridgev2.MatrixReadReceipt) error {
	log := zerolog.Ctx(ctx).With().Str("event", "read_receipt").Str("chat_guid", string(receipt.Portal.ID)).Logger()
	read := receipt.ExactMessage
	if read == nil {
		// Beeper puts the receipt on the room's newest event, which can be a tapback or a room
		// update; reading it reads every message before it.
		var err error
		if read, err = c.login.Bridge.DB.Message.GetLastNonFakePartAtOrBeforeTime(ctx, receipt.Portal.PortalKey, receipt.ReadUpTo); err != nil {
			return err
		}
		if read == nil {
			log.Info().Stringer("event_id", receipt.EventID).Msg("Ignored read receipt from Beeper in a room with no bridged message before it")
			return nil
		}
	}
	marked, err := c.core.MarkReadThrough(ctx, string(receipt.Portal.ID), string(read.ID))
	log.Info().Str("guid", string(read.ID)).Bool("marked_read", marked).Msg("Handled read receipt from Beeper")
	return err
}

func (c *Client) HandleMatrixTyping(ctx context.Context, typing *bridgev2.MatrixTyping) error {
	chatGUID, err := c.core.Target(ctx, string(typing.Portal.ID))
	if errors.Is(err, core.ErrNoChat) {
		// A room started from Beeper has no chat to type in until its first message.
		return nil
	} else if err != nil {
		return err
	}
	return c.core.SetTyping(ctx, chatGUID, typing.IsTyping)
}

// PreHandleMatrixReaction keeps one tapback per person per message, as iMessage does, under its
// emoji in Matrix's form: Messages reports 👍 bare where Beeper sends it with a variation selector.
func (c *Client) PreHandleMatrixReaction(_ context.Context, msg *bridgev2.MatrixReaction) (bridgev2.MatrixReactionPreResponse, error) {
	return bridgev2.MatrixReactionPreResponse{
		SenderID:     networkid.UserID(c.login.RemoteName),
		Emoji:        variationselector.Add(msg.Content.RelatesTo.Key),
		MaxReactions: 1,
	}, nil
}

func (c *Client) HandleMatrixReaction(ctx context.Context, msg *bridgev2.MatrixReaction) (*database.Reaction, error) {
	chatGUID, err := c.chatOf(ctx, msg.TargetMessage.ID)
	if err != nil {
		return nil, err
	}
	return &database.Reaction{}, c.core.SetTapback(ctx, chatGUID, string(msg.TargetMessage.ID), msg.PreHandleResp.Emoji, false)
}

func (c *Client) HandleMatrixReactionRemove(ctx context.Context, msg *bridgev2.MatrixReactionRemove) error {
	chatGUID, err := c.chatOf(ctx, msg.TargetReaction.MessageID)
	if err != nil {
		return err
	}
	return c.core.SetTapback(ctx, chatGUID, string(msg.TargetReaction.MessageID), msg.TargetReaction.Emoji, true)
}

func (c *Client) HandleMatrixEdit(ctx context.Context, msg *bridgev2.MatrixEdit) error {
	chatGUID, err := c.chatOf(ctx, msg.EditTarget.ID)
	if err != nil {
		return err
	}
	return c.core.Edit(ctx, chatGUID, string(msg.EditTarget.ID), msg.Content.Body)
}

// chatOf is the chat a message is in, of the several a conversation can have.
func (c *Client) chatOf(ctx context.Context, guid networkid.MessageID) (string, error) {
	chatGUID, _, err := c.core.MessageChat(ctx, string(guid))
	return chatGUID, err
}

// HandleMatrixMessageRemove unsends a message this account sent; iMessage can't delete anyone
// else's for everyone.
func (c *Client) HandleMatrixMessageRemove(ctx context.Context, msg *bridgev2.MatrixMessageRemove) error {
	if msg.TargetMessage.SenderID != networkid.UserID(c.login.RemoteName) {
		return bridgev2.ErrUnsupportedMessageType
	}
	chatGUID, err := c.chatOf(ctx, msg.TargetMessage.ID)
	if err != nil {
		return err
	}
	return c.core.Unsend(ctx, chatGUID, string(msg.TargetMessage.ID))
}

// HandleMatrixDeleteChat deletes every chat of the conversation in Messages, for this account
// only: iMessage can't delete a chat for anyone else.
func (c *Client) HandleMatrixDeleteChat(ctx context.Context, msg *bridgev2.MatrixDeleteChat) error {
	if msg.Content.DeleteForEveryone {
		return bridgev2.ErrDeleteChatNotSupported
	}
	guid := string(msg.Portal.ID)
	c.lock.Lock()
	c.deleting[guid] = true
	c.lock.Unlock()
	err := c.core.DeleteChat(ctx, guid)
	if err != nil {
		c.lock.Lock()
		delete(c.deleting, guid)
		c.lock.Unlock()
	}
	zerolog.Ctx(ctx).Info().Str("event", "chat_delete").Str("chat_guid", guid).Err(err).Msg("Deleted chat from Beeper in iMessage")
	if errors.Is(err, core.ErrNoChat) {
		// A room started from Beeper and never sent in has nothing to delete in Messages.
		return nil
	}
	return err
}
