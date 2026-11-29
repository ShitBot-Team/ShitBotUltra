package bootstrap

import (
	"slices"
	"strings"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

const observedConversationLimit = 256

// ObservedConversation exposes only the opaque routing address. It deliberately
// omits message text, sender identities and any authorization code in a message.
type ObservedConversation struct {
	ConnectionID string               `json:"connection_id"`
	Conversation adapter.Conversation `json:"conversation"`
	LastSeenAt   time.Time            `json:"last_seen_at"`
}

func (c ObservedConversation) key() string {
	return c.ConnectionID + "\x1f" + c.Conversation.Key()
}

// ObserveConversation runs at the adapter ingress, before routes are matched.
// This lets administrators discover official QQ openids before creating a route.
func (e *Engine) ObserveConversation(event adapter.Event) {
	now := time.Now().UTC()
	if event.Type != "message" || !adapter.ValidID(event.ConnectionID) ||
		!adapter.ValidID(event.ID) || event.Conversation.Validate() != nil ||
		event.Sender.Validate() != nil || event.OccurredAt.IsZero() ||
		now.Sub(event.OccurredAt) > 2*time.Minute || event.OccurredAt.After(now.Add(30*time.Second)) ||
		e.Adapters[event.ConnectionID] == nil {
		return
	}
	value := ObservedConversation{ConnectionID: event.ConnectionID, Conversation: event.Conversation, LastSeenAt: now}
	key := value.key()
	e.conversationMu.Lock()
	if e.conversations == nil {
		e.conversations = make(map[string]ObservedConversation)
	}
	_, exists := e.conversations[key]
	if !exists && len(e.conversations) >= observedConversationLimit {
		oldestKey := ""
		var oldest time.Time
		for candidateKey, candidate := range e.conversations {
			if oldestKey == "" || candidate.LastSeenAt.Before(oldest) || (candidate.LastSeenAt.Equal(oldest) && candidateKey < oldestKey) {
				oldestKey, oldest = candidateKey, candidate.LastSeenAt
			}
		}
		delete(e.conversations, oldestKey)
	}
	e.conversations[key] = value
	e.conversationMu.Unlock()
	if !exists {
		e.Events.Publish("conversation.observed", value)
	}
}

// Conversations returns a snapshot of at most 256 recently observed addresses.
// The registry is memory-only and starts empty after every Core restart.
func (e *Engine) Conversations() []ObservedConversation {
	e.conversationMu.Lock()
	items := make([]ObservedConversation, 0, len(e.conversations))
	for _, value := range e.conversations {
		items = append(items, value)
	}
	e.conversationMu.Unlock()
	slices.SortFunc(items, func(a, b ObservedConversation) int {
		if order := b.LastSeenAt.Compare(a.LastSeenAt); order != 0 {
			return order
		}
		return strings.Compare(a.key(), b.key())
	})
	return items
}
