package matrix

import (
	"slices"
	"strings"
	"sync"
	"time"
)

// echoWindow is how long after a send Messages' own row for it can still turn up.
const echoWindow = time.Minute

// sends holds the texts Beeper sent until Messages records them. A text send stays pending in
// Beeper until its row comes back from the watch feed, because Messages can save it under a GUID
// of its own (openclaw/imsg#385): that row's GUID becomes the message's ID.
type sends struct {
	lock    sync.Mutex
	pending []sentText
}

type sentText struct {
	chatGUID, guid, text string
	at                   time.Time
}

func (s *sends) add(chatGUID, guid, text string, at time.Time) {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.pending = append(s.pending, sentText{chatGUID: chatGUID, guid: guid, text: text, at: at})
}

func (s *sends) remove(guid string) {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.take(func(p sentText) bool { return p.guid == guid })
}

// echoOf is the GUID Beeper sent a message from me under, which Messages recorded as guid, or
// empty when the message isn't a send from Beeper. A send Messages kept the GUID of matches by
// GUID, and one it saved under a GUID of its own by chat and text.
func (s *sends) echoOf(chatGUID, guid, text string, at time.Time) string {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.pending = slices.DeleteFunc(s.pending, func(p sentText) bool { return at.Sub(p.at) > echoWindow })
	if sent, ok := s.take(func(p sentText) bool { return strings.EqualFold(p.guid, guid) }); ok {
		return sent.guid
	}
	sent, _ := s.take(func(p sentText) bool { return chatIdentifier(p.chatGUID) == chatIdentifier(chatGUID) && p.text == text })
	return sent.guid
}

// chatIdentifier is a chat's GUID without its service prefix, which chat.db and Messages' registry
// can write differently ("any;-;+1555…" and "iMessage;-;+1555…"). A first send to a new chat goes
// to its address, which this keeps as it is.
func chatIdentifier(chat string) string {
	return chat[strings.LastIndex(chat, ";")+1:]
}

// take removes and returns the oldest pending send that matches.
func (s *sends) take(match func(sentText) bool) (sentText, bool) {
	for i, p := range s.pending {
		if match(p) {
			s.pending = append(s.pending[:i], s.pending[i+1:]...)
			return p, true
		}
	}
	return sentText{}, false
}
