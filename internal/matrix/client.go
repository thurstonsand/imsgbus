package matrix

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"sync"
	"time"

	"github.com/nyaruka/phonenumbers/v2"
	"github.com/rs/zerolog"
	"go.mau.fi/util/jsontime"
	"go.mau.fi/util/variationselector"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/bridgev2/simplevent"
	"maunium.net/go/mautrix/bridgev2/status"
	"maunium.net/go/mautrix/event"

	"github.com/thurstonsand/imsgbus/internal/contacts"
	"github.com/thurstonsand/imsgbus/internal/core"
)

// Client bridges one login's messages between core and its Matrix portals.
type Client struct {
	login  *bridgev2.UserLogin
	core   *core.Service
	cursor *cursor

	// merging keeps one migration of rooms to conversations running at a time.
	merging sync.Mutex

	lock   sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	// refill holds the conversations whose room took in others' chats and so may be missing
	// their messages newer than its own.
	refill map[string]bool
	// deleting holds the conversations Beeper is deleting, whose deletion in Messages the chat
	// watch would otherwise bring back to delete again.
	deleting map[string]bool
	// filtered holds, for each conversation, whether Messages' filter sorted its newest message
	// out of the conversation list, which its room follows by being low priority.
	filtered map[string]bool
	sends    sends
}

var (
	_ bridgev2.NetworkAPI                    = (*Client)(nil)
	_ bridgev2.ReadReceiptHandlingNetworkAPI = (*Client)(nil)
	_ bridgev2.TypingHandlingNetworkAPI      = (*Client)(nil)
	_ bridgev2.ReactionHandlingNetworkAPI    = (*Client)(nil)
	_ bridgev2.EditHandlingNetworkAPI        = (*Client)(nil)
	_ bridgev2.RedactionHandlingNetworkAPI   = (*Client)(nil)
	_ bridgev2.BackfillingNetworkAPI         = (*Client)(nil)
	_ bridgev2.DeleteChatHandlingNetworkAPI  = (*Client)(nil)
	_ bridgev2.IdentifierResolvingNetworkAPI = (*Client)(nil)
)

const watchRetryDelay = 5 * time.Second

func (c *Client) Connect(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	c.lock.Lock()
	c.ctx, c.cancel = ctx, cancel
	c.lock.Unlock()
	c.login.BridgeState.Send(status.BridgeState{StateEvent: status.StateConnected})
	// Before anything queues an event to a portal it may delete.
	if err := c.mergePortals(ctx); err != nil {
		zerolog.Ctx(ctx).Err(err).Msg("Failed to merge the portals of a person's chats")
	}
	if err := c.rekeySenders(ctx); err != nil {
		zerolog.Ctx(ctx).Err(err).Msg("Failed to move senders to their person")
	}
	go c.syncChats(ctx)
	go c.keep(ctx, "message watch", func() error {
		err := c.core.Watch(ctx, c.cursor.position(), true, func(evt core.Event) { c.handle(ctx, evt) })
		if _, ok := errors.AsType[*core.OverflowError](err); ok {
			// The cursor is still before every row the watch didn't finish, so resume from it.
			return nil
		}
		return err
	})
	go c.keep(ctx, "receipt watch", func() error {
		return c.core.WatchReceipts(ctx, func(r core.Receipt) { c.handleReceipt(ctx, r) })
	})
	go c.keep(ctx, "typing watch", func() error {
		return c.core.WatchTyping(ctx, func(t core.Typing) { c.handleTyping(t) })
	})
	go c.keep(ctx, "chat watch", func() error {
		return c.core.WatchChats(ctx, func(s core.ChatState) { c.handleChatState(ctx, s) })
	})
}

func (c *Client) Disconnect() {
	c.lock.Lock()
	defer c.lock.Unlock()
	if c.cancel != nil {
		c.cancel()
	}
}

// keep runs a watch until ctx ends, restarting it when it ends early.
func (c *Client) keep(ctx context.Context, name string, run func() error) {
	log := zerolog.Ctx(ctx).With().Str("watch", name).Logger()
	for {
		err := run()
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			log.Warn().Str("event", "watch_restart").Msg("Watch fell behind; resuming")
			continue
		}
		log.Err(err).Str("event", "watch_restart").Msg("Watch ended; retrying")
		select {
		case <-ctx.Done():
			return
		case <-time.After(watchRetryDelay):
		}
	}
}

// syncChats brings every conversation with a message into Beeper and refreshes its info. Only a
// new portal backfills: the message watch replays what existing ones missed.
func (c *Client) syncChats(ctx context.Context) {
	chats, err := c.core.RecentChats(ctx, time.Time{})
	if err != nil {
		zerolog.Ctx(ctx).Err(err).Msg("Failed to list chats")
		return
	}
	newest := map[string]core.Chat{}
	for _, chat := range chats {
		id := c.core.ConversationID(chat.GUID)
		if known, ok := newest[id]; !ok || chat.LastMessage.After(known.LastMessage) {
			newest[id] = chat
		}
	}
	for id, chat := range newest {
		if !chat.IsGroup {
			c.lock.Lock()
			c.filtered[id] = core.Filtered(chat.GUID)
			c.lock.Unlock()
		}
		c.bringIn(id, chat.LastMessage)
	}
}

// bringIn creates a chat's portal if it has none, with its history, and refreshes its info. A room
// that already exists backfills only after a merge: the watch delivers the rest, including the
// first messages of a room started from Beeper, whose echoes a backfill would otherwise duplicate.
func (c *Client) bringIn(chatGUID string, lastMessage time.Time) {
	c.login.QueueRemoteEvent(&simplevent.ChatResync{
		Type:            bridgev2.RemoteEventChatResync,
		PortalKey:       c.portalKey(chatGUID),
		CreatePortal:    true,
		GetChatInfoFunc: c.GetChatInfo,
		LatestMessageTS: lastMessage,
		CheckNeedsBackfillFunc: func(context.Context, *database.Message) (bool, error) {
			c.lock.Lock()
			defer c.lock.Unlock()
			refill := c.refill[chatGUID]
			delete(c.refill, chatGUID)
			return refill, nil
		},
	})
}

// handleChatState deletes a deleted chat's portal, and brings back a chat recovered from Recently
// Deleted, with the history it got back.
func (c *Client) handleChatState(ctx context.Context, s core.ChatState) {
	log := zerolog.Ctx(ctx).With().Str("event", "chat_state").Str("chat_guid", s.GUID).Bool("deleted", s.Deleted).Logger()
	if !s.Deleted {
		log.Info().Msg("Bringing in a chat recovered in iMessage, or new to it")
		c.bringIn(s.GUID, time.Time{})
		return
	}
	id := c.core.ConversationID(s.GUID)
	c.lock.Lock()
	ours := c.deleting[id]
	delete(c.deleting, id)
	c.lock.Unlock()
	if ours {
		return
	}
	conversation, err := c.core.Conversation(ctx, s.GUID)
	if err != nil {
		log.Err(err).Msg("Failed to look up the conversation of a deleted chat")
		return
	}
	if len(conversation.Chats) > 0 {
		return
	}
	// Looking a portal up by key creates it, so only an existing room is deleted.
	portal, err := c.login.Bridge.GetExistingPortalByKey(ctx, c.portalKey(id))
	if err != nil {
		log.Err(err).Msg("Failed to look up the portal of a deleted chat")
		return
	}
	if portal == nil || portal.MXID == "" {
		return
	}
	log.Info().Msg("Deleting a chat deleted in iMessage")
	c.login.QueueRemoteEvent(&simplevent.ChatDelete{
		Type:      bridgev2.RemoteEventChatDelete,
		PortalKey: portal.PortalKey,
		Timestamp: time.Now(),
		OnlyForMe: true,
	})
}

func (c *Client) handle(ctx context.Context, evt core.Event) {
	c.logInbound(evt)
	switch evt := evt.(type) {
	case core.Message:
		// A send from Beeper is pending under the GUID it was sent with, which its row may not have.
		txn := evt.GUID
		fromBeeper := false
		if evt.IsFromMe {
			if sent := c.sends.echoOf(evt.ChatGUID, evt.GUID, evt.Text, evt.Time); sent != "" {
				txn, fromBeeper = sent, true
				if sent != evt.GUID {
					c.login.Log.Info().Str("chat_guid", evt.ChatGUID).Str("sent_guid", sent).Str("guid", evt.GUID).Msg("Messages recorded a send from Beeper under another GUID")
				}
			}
		}
		c.cursor.start(evt.RowID)
		if !evt.IsGroup {
			c.reclassify(evt.ChatGUID)
		}
		c.login.QueueRemoteEvent(&simplevent.Message[core.Message]{
			Type:         bridgev2.RemoteEventMessage,
			PortalKey:    c.portalKey(evt.ChatGUID),
			CreatePortal: true,
			Sender:       c.sender(evt.IsFromMe, evt.Sender),
			Timestamp:    evt.Time,
			StreamOrder:  evt.RowID,
			PostHandleFunc: func(ctx context.Context, _ *bridgev2.Portal) {
				c.cursor.finish(ctx, evt.RowID)
				if fromBeeper {
					c.checkSent(ctx, evt.ChatGUID, evt.GUID)
				}
			},
			ID:                 networkid.MessageID(evt.GUID),
			TransactionID:      networkid.TransactionID(txn),
			Data:               evt,
			ConvertMessageFunc: convertMessage,
		})
	case core.Tapback:
		c.cursor.start(evt.RowID)
		evtType := bridgev2.RemoteEventReaction
		if evt.Removed {
			evtType = bridgev2.RemoteEventReactionRemove
		} else if !evt.IsFromMe {
			c.removeMovedTapback(ctx, evt)
		}
		c.login.QueueRemoteEvent(&simplevent.Reaction{
			Type:      evtType,
			PortalKey: c.portalKey(evt.ChatGUID),
			Sender:    c.sender(evt.IsFromMe, evt.Sender),
			Timestamp: evt.Time,
			PostHandleFunc: func(ctx context.Context, _ *bridgev2.Portal) {
				c.cursor.finish(ctx, evt.RowID)
			},
			TargetMessage: networkid.MessageID(evt.Target),
			// The form PreHandleMatrixReaction keeps, so the echo of a tapback from Beeper matches it.
			Emoji: variationselector.Add(evt.Emoji),
		})
	case core.Edit:
		c.login.QueueRemoteEvent(&simplevent.Message[core.Edit]{
			Type:            bridgev2.RemoteEventEdit,
			PortalKey:       c.portalKey(evt.ChatGUID),
			Sender:          c.sender(evt.IsFromMe, evt.Sender),
			Timestamp:       evt.Time,
			TargetMessage:   networkid.MessageID(evt.GUID),
			Data:            evt,
			ConvertEditFunc: convertEdit,
		})
	case core.Unsend:
		c.login.QueueRemoteEvent(&simplevent.MessageRemove{
			Type:          bridgev2.RemoteEventMessageRemove,
			PortalKey:     c.portalKey(evt.ChatGUID),
			Sender:        c.sender(evt.IsFromMe, evt.Sender),
			Timestamp:     evt.Time,
			TargetMessage: networkid.MessageID(evt.GUID),
		})
	case core.ChatChange:
		c.login.QueueRemoteEvent(&simplevent.ChatResync{
			Type:      bridgev2.RemoteEventChatResync,
			PortalKey: c.portalKey(evt.Chat.GUID),
			ChatInfo:  c.chatInfo(evt.Chat),
		})
	}
}

// reclassify moves a conversation's room in or out of low priority when the chat its newest
// message is in, which Messages' filter chose, is filtered and the one before wasn't, or the
// other way round. Only a change moves it, since dropping the tag also drops Favourite.
func (c *Client) reclassify(chatGUID string) {
	id := c.core.ConversationID(chatGUID)
	filtered := core.Filtered(chatGUID)
	c.lock.Lock()
	was, known := c.filtered[id]
	c.filtered[id] = filtered
	c.lock.Unlock()
	if !known || was == filtered {
		return
	}
	tag := event.RoomTag("")
	if filtered {
		tag = event.RoomTagLowPriority
	}
	c.login.Log.Info().Str("event", "reclassify").Str("chat_guid", chatGUID).Bool("filtered", filtered).Msg("Messages' filter moved a conversation")
	c.login.QueueRemoteEvent(&simplevent.ChatResync{
		Type:      bridgev2.RemoteEventChatResync,
		PortalKey: c.portalKey(id),
		ChatInfo:  &bridgev2.ChatInfo{UserLocal: &bridgev2.UserLocalPortalInfo{Tag: &tag}},
	})
}

// logInbound records each event the watch hands to Beeper, with how long after it happened.
func (c *Client) logInbound(evt core.Event) {
	log := c.login.Log.Info().Str("event", "inbound")
	var at time.Time
	switch evt := evt.(type) {
	case core.Message:
		log = log.Str("kind", "message").Str("chat_guid", evt.ChatGUID).Str("guid", evt.GUID).Str("sender", evt.Sender).Bool("from_me", evt.IsFromMe).
			Bool("group", evt.IsGroup).Int("files", len(evt.Attachments)).Str("app", evt.App)
		at = evt.Time
	case core.Tapback:
		log = log.Str("kind", "tapback").Str("chat_guid", evt.ChatGUID).Str("guid", evt.GUID).Str("target", evt.Target).Str("sender", evt.Sender).Bool("from_me", evt.IsFromMe)
		at = evt.Time
	case core.Edit:
		log = log.Str("kind", "edit").Str("chat_guid", evt.ChatGUID).Str("guid", evt.GUID).Str("sender", evt.Sender).Bool("from_me", evt.IsFromMe)
		at = evt.Time
	case core.Unsend:
		log = log.Str("kind", "unsend").Str("chat_guid", evt.ChatGUID).Str("guid", evt.GUID).Str("sender", evt.Sender).Bool("from_me", evt.IsFromMe)
		at = evt.Time
	case core.ChatChange:
		log = log.Str("kind", "chat_change").Str("chat_guid", evt.Chat.GUID)
	}
	if !at.IsZero() {
		log = log.Int64("lag_ms", time.Since(at).Milliseconds())
	}
	log.Msg("Bridging event from iMessage")
}

// removeMovedTapback removes the tapback a new one replaces when rekeySenders moved it from
// another ghost: bridgev2 would redact it as the person's ghost, which may not redact an event
// it didn't send, so the bot removes it first.
func (c *Client) removeMovedTapback(ctx context.Context, evt core.Tapback) {
	person := c.ghostID(evt.Sender)
	ghost, err := c.login.Bridge.GetGhostByID(ctx, person)
	if err != nil {
		zerolog.Ctx(ctx).Err(err).Str("ghost_id", string(person)).Msg("Failed to load the ghost of a tapback's sender")
		return
	}
	reactions, err := c.login.Bridge.DB.Reaction.GetAllToMessageBySender(ctx, c.login.ID, networkid.MessageID(evt.Target), person)
	if err != nil {
		zerolog.Ctx(ctx).Err(err).Str("target", evt.Target).Msg("Failed to look up the tapback a new one replaces")
		return
	}
	for _, r := range reactions {
		if r.SenderMXID == ghost.Intent.GetMXID() {
			continue
		}
		c.login.QueueRemoteEvent(&simplevent.Reaction{
			Type:          bridgev2.RemoteEventReactionRemove,
			PortalKey:     c.portalKey(evt.ChatGUID),
			Sender:        bridgev2.EventSender{Sender: person},
			Timestamp:     evt.Time,
			TargetMessage: networkid.MessageID(evt.Target),
			Emoji:         r.Emoji,
		})
	}
}

func (c *Client) handleReceipt(ctx context.Context, r core.Receipt) {
	evtType := bridgev2.RemoteEventReadReceipt
	switch r.Kind {
	case core.Failed:
		c.markFailed(ctx, r.ChatGUID, r.GUID)
		return
	case core.Recovered:
		c.markStatus(ctx, r.ChatGUID, r.GUID, "Messages sent a message it had failed", &bridgev2.MessageStatus{
			Status:    event.MessageStatusSuccess,
			IsCertain: true,
		})
		return
	case core.Delivered:
		evtType = bridgev2.RemoteEventDeliveryReceipt
	case core.Read:
	}
	sender := c.self()
	if r.IsFromMe {
		other, ok := otherHandle(r.ChatGUID)
		if !ok {
			// Groups report delivery and reads for no one in particular.
			return
		}
		sender = bridgev2.EventSender{Sender: c.ghostID(other)}
	}
	zerolog.Ctx(ctx).Info().Str("event", "receipt").Str("chat_guid", r.ChatGUID).Str("guid", r.GUID).Stringer("type", evtType).Bool("from_me", r.IsFromMe).
		Int64("lag_ms", time.Since(r.Time).Milliseconds()).Msg("Bridging receipt from iMessage")
	c.login.QueueRemoteEvent(&simplevent.Receipt{
		Type:                evtType,
		PortalKey:           c.portalKey(r.ChatGUID),
		Sender:              sender,
		Timestamp:           r.Time,
		LastTarget:          networkid.MessageID(r.GUID),
		Targets:             []networkid.MessageID{networkid.MessageID(r.GUID)},
		ReadUpTo:            r.Time,
		ReadUpToStreamOrder: r.RowID,
	})
}

// checkSent marks a send from Beeper failed if Messages already failed it by the time its echo was
// saved. The chat.db watch can report that failure before the echo gives the message a record to
// mark, and then markFailed finds nothing; a failure after the save is the watch's to report.
func (c *Client) checkSent(ctx context.Context, chatGUID, guid string) {
	failed, err := c.core.SendFailed(ctx, guid)
	if err != nil {
		zerolog.Ctx(ctx).Err(err).Str("chat_guid", chatGUID).Str("guid", guid).Msg("Failed to check whether Messages sent a message")
	} else if failed {
		c.markFailed(ctx, chatGUID, guid)
	}
}

// markFailed shows a message Messages couldn't send as failed in Beeper, which marked it sent when
// Messages took it.
func (c *Client) markFailed(ctx context.Context, chatGUID, guid string) {
	c.markStatus(ctx, chatGUID, guid, "Messages couldn't send a message", &bridgev2.MessageStatus{
		Status:      event.MessageStatusFail,
		ErrorReason: event.MessageStatusNetworkError,
		Message:     "Messages on the Mac couldn't send this",
		IsCertain:   true,
	})
}

// markStatus sets the send status Beeper shows on every part of a message, saying what happened.
func (c *Client) markStatus(ctx context.Context, chatGUID, guid, happened string, status *bridgev2.MessageStatus) {
	log := zerolog.Ctx(ctx).With().Str("event", "send_status").Str("status", string(status.Status)).
		Str("chat_guid", chatGUID).Str("guid", guid).Logger()
	parts, err := c.login.Bridge.DB.Message.GetAllPartsByID(ctx, c.login.ID, networkid.MessageID(guid))
	if err != nil {
		log.Err(err).Msg("Failed to look up a message to set its send status")
		return
	}
	if len(parts) == 0 {
		// A send from Beeper whose echo isn't saved yet; checkSent marks it once it is.
		log.Info().Msg(happened + ", before the bridge saved it")
		return
	}
	portal, err := c.login.Bridge.GetExistingPortalByKey(ctx, parts[0].Room)
	if err != nil || portal == nil || portal.MXID == "" {
		log.Err(err).Msg("Failed to find the room of a message to set its send status")
		return
	}
	level := zerolog.InfoLevel
	if status.Status == event.MessageStatusFail {
		level = zerolog.WarnLevel
	}
	log.WithLevel(level).Msg(happened)
	for _, part := range parts {
		c.login.Bridge.Matrix.SendMessageStatus(ctx, status, &bridgev2.MessageStatusEventInfo{
			RoomID:        portal.MXID,
			SourceEventID: part.MXID,
			EventType:     event.EventMessage,
			Sender:        part.SenderMXID,

			IsSourceEventDoublePuppeted: part.IsDoublePuppeted,
		})
	}
}

// typingTimeout is how long Beeper shows someone typing without hearing they stopped.
const typingTimeout = 60 * time.Second

func (c *Client) handleTyping(t core.Typing) {
	other, ok := otherHandle(t.ChatGUID)
	if !ok {
		return
	}
	timeout := time.Duration(0)
	if t.IsTyping {
		timeout = typingTimeout
	}
	c.login.QueueRemoteEvent(&simplevent.Typing{
		EventMeta: simplevent.EventMeta{
			Type:      bridgev2.RemoteEventTyping,
			PortalKey: c.portalKey(t.ChatGUID),
			Sender:    bridgev2.EventSender{Sender: c.ghostID(other)},
		},
		Timeout: timeout,
	})
}

// otherHandle is the other side of a one-on-one chat, from its GUID ("any;-;+15551234567").
func otherHandle(chatGUID string) (string, bool) {
	_, after, ok := strings.Cut(chatGUID, ";-;")
	return after, ok
}

// portalKey is the portal of the conversation a chat is part of.
func (c *Client) portalKey(chatGUID string) networkid.PortalKey {
	return networkid.PortalKey{ID: networkid.PortalID(c.core.ConversationID(chatGUID)), Receiver: c.login.ID}
}

func (c *Client) sender(isFromMe bool, handle string) bridgev2.EventSender {
	if isFromMe {
		return c.self()
	}
	return bridgev2.EventSender{Sender: c.ghostID(handle)}
}

// ghostID is the one ghost of a person, whichever of their addresses, and whichever chat Messages'
// filter put their message in. Every other network's bridge has one ghost per person, and Beeper
// counts a room's ghosts to tell a one-on-one chat from a group.
func (c *Client) ghostID(handle string) networkid.UserID {
	return networkid.UserID(c.core.Identity(handle))
}

func (c *Client) self() bridgev2.EventSender {
	return bridgev2.EventSender{IsFromMe: true, SenderLogin: c.login.ID, Sender: networkid.UserID(c.login.RemoteName)}
}

// ResolveIdentifier finds the person at a phone number or email address, and with createChat, the
// room of their conversation, which has no chat in Messages until its first message.
func (c *Client) ResolveIdentifier(ctx context.Context, identifier string, createChat bool) (*bridgev2.ResolveIdentifierResponse, error) {
	address, err := startAddress(identifier)
	if err != nil {
		return nil, err
	}
	ghost, err := c.login.Bridge.GetGhostByID(ctx, c.ghostID(address))
	if err != nil {
		return nil, err
	}
	resp := &bridgev2.ResolveIdentifierResponse{Ghost: ghost, UserID: ghost.ID, UserInfo: userInfo(c.core, ghost)}
	if !createChat {
		return resp, nil
	}
	portal, err := c.login.Bridge.GetPortalByKey(ctx, c.portalKey("any;-;"+address))
	if err != nil {
		return nil, err
	}
	meta, ok := portal.Metadata.(*PortalMetadata)
	if !ok {
		return nil, fmt.Errorf("portal %s has metadata of type %T", portal.ID, portal.Metadata)
	}
	meta.StartAddress = address
	if err = portal.Save(ctx); err != nil {
		return nil, err
	}
	resp.Chat = &bridgev2.CreateChatResponse{
		PortalKey:  portal.PortalKey,
		Portal:     portal,
		PortalInfo: c.chatInfo(core.Chat{Participants: []string{address}}),
	}
	return resp, nil
}

// startAddress is the address a chat can start at, as Messages writes it: a phone number in E.164
// or an email address.
func startAddress(identifier string) (string, error) {
	identifier = strings.TrimSpace(identifier)
	if strings.Contains(identifier, "@") {
		if parsed, err := mail.ParseAddress(identifier); err != nil || parsed.Address != identifier {
			return "", bridgev2.RespError(mautrix.MInvalidParam.WithMessage("%q is not an email address", identifier))
		}
		return contacts.Normalize(identifier), nil
	}
	number, err := phonenumbers.Parse(identifier, "US")
	if err != nil || !phonenumbers.IsValidNumber(number) {
		return "", bridgev2.RespError(mautrix.MInvalidParam.WithMessage("%q is neither a phone number nor an email address", identifier))
	}
	return phonenumbers.Format(number, phonenumbers.E164), nil
}

func (c *Client) IsLoggedIn() bool { return true }

func (c *Client) LogoutRemote(context.Context) {}

func (c *Client) IsThisUser(_ context.Context, userID networkid.UserID) bool {
	return string(userID) == c.login.RemoteName
}

// GetChatInfo describes a conversation by the chat with its newest message, so its room is low
// priority while Messages' filter has that chat out of the conversation list.
func (c *Client) GetChatInfo(ctx context.Context, portal *bridgev2.Portal) (*bridgev2.ChatInfo, error) {
	conversation, err := c.core.Conversation(ctx, string(portal.ID))
	if errors.Is(err, core.ErrNoChat) || err == nil && len(conversation.Chats) == 0 {
		// A chat started from Beeper has no chat in Messages until its first message.
		if portal.RoomType == database.RoomTypeDM && portal.OtherUserID != "" {
			return c.chatInfo(core.Chat{Participants: []string{string(portal.OtherUserID)}}), nil
		}
		return nil, fmt.Errorf("conversation %s: %w", portal.ID, core.ErrNoChat)
	} else if err != nil {
		return nil, err
	}
	info, err := c.core.Chat(ctx, conversation.Chats[0])
	if err != nil {
		return nil, err
	}
	return c.chatInfo(info), nil
}

// chatInfo describes a chat.
func (c *Client) chatInfo(chat core.Chat) *bridgev2.ChatInfo {
	members := &bridgev2.ChatMemberList{
		IsFull:    true,
		MemberMap: bridgev2.ChatMemberMap{},
	}
	members.MemberMap.Set(bridgev2.ChatMember{EventSender: c.self()})
	for _, handle := range chat.Participants {
		members.MemberMap.Set(bridgev2.ChatMember{Sender: c.ghostID(handle)})
	}
	info := &bridgev2.ChatInfo{Members: members, CanBackfill: true}
	if chat.IsGroup {
		info.Type = new(database.RoomTypeDefault)
		if chat.Name != "" {
			info.Name = &chat.Name
		}
	} else {
		info.Type = new(database.RoomTypeDM)
		if len(chat.Participants) == 1 {
			members.OtherUserID = c.ghostID(chat.Participants[0])
			// Messages files these under Transactions, Promotions or Unknown Senders.
			if _, category := core.Address(chat.Participants[0]); category != "" {
				info.UserLocal = &bridgev2.UserLocalPortalInfo{Tag: new(event.RoomTagLowPriority)}
			}
		}
	}
	return info
}

func (c *Client) GetUserInfo(_ context.Context, ghost *bridgev2.Ghost) (*bridgev2.UserInfo, error) {
	return userInfo(c.core, ghost), nil
}

// userInfo shows a ghost as its contact, with their photo and every address, or as its address
// written out.
func userInfo(service *core.Service, ghost *bridgev2.Ghost) *bridgev2.UserInfo {
	address := string(ghost.ID)
	name := service.Name(address)
	if name == address {
		name = displayAddress(address)
	}
	addresses := []string{address}
	if contact, ok := service.Contact(address); ok {
		addresses = addresses[:0]
		for _, h := range contact.Handles {
			// A handle another contact also lists has a ghost of its own.
			if service.Identity(h.Value) == address {
				addresses = append(addresses, h.Value)
			}
		}
	}
	identifiers := make([]string, len(addresses))
	for i, a := range addresses {
		identifiers[i] = "tel:" + a
		if strings.Contains(a, "@") {
			identifiers[i] = "mailto:" + a
		}
	}
	info := &bridgev2.UserInfo{Name: &name, Identifiers: identifiers}
	if photo := service.Photo(address); photo != nil {
		sum := sha256.Sum256(photo)
		info.Avatar = &bridgev2.Avatar{
			ID:  networkid.AvatarID(hex.EncodeToString(sum[:8])),
			Get: func(context.Context) ([]byte, error) { return photo, nil },
		}
	} else if ghost.AvatarID != "" {
		info.Avatar = &bridgev2.Avatar{Remove: true}
	}
	return info
}

// displayAddress writes a phone number the way it reads internationally, as "+1 555-201-3344";
// anything else, such as an email or a short code, stays as it is.
func displayAddress(address string) string {
	number, err := phonenumbers.Parse(address, "US")
	if err != nil || !phonenumbers.IsValidNumber(number) {
		return address
	}
	return phonenumbers.Format(number, phonenumbers.INTERNATIONAL)
}

// Apple lets a sender edit a message for 15 minutes and unsend it for 2.
var (
	editWindow   = 15 * time.Minute
	unsendWindow = 2 * time.Minute
)

func (c *Client) GetCapabilities(context.Context, *bridgev2.Portal) *event.RoomFeatures {
	file := &event.FileFeatures{
		MimeTypes: map[string]event.CapabilitySupportLevel{"*/*": event.CapLevelFullySupported},
		MaxSize:   100 << 20,
		Caption:   event.CapLevelPartialSupport,
	}
	return &event.RoomFeatures{
		ID: "house.thurstons.imsgbus.capabilities.v4",
		File: event.FileFeatureMap{
			event.MsgImage:    file,
			event.MsgVideo:    file,
			event.MsgAudio:    file,
			event.MsgFile:     file,
			event.CapMsgVoice: file,
		},
		Reply:               event.CapLevelFullySupported,
		Edit:                event.CapLevelFullySupported,
		EditMaxAge:          new(jsontime.S(editWindow)),
		Delete:              event.CapLevelFullySupported,
		DeleteMaxAge:        new(jsontime.S(unsendWindow)),
		Reaction:            event.CapLevelFullySupported,
		ReactionCount:       1,
		ReadReceipts:        true,
		TypingNotifications: true,
		DeleteChat:          true,
	}
}
