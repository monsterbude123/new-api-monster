package concurrency

import (
	"sync"
	"sync/atomic"
	"time"
)

// queueFeedCapacity is the rolling window size of the admin queue feed: the
// most recent queueFeedCapacity request lifecycles are kept, older ones are
// dropped. Fixed cap = fixed memory: the feed can never grow with traffic.
const queueFeedCapacity = 50

// QueueFeedEntry is ONE request's bounded-queue / concurrency-gate lifecycle
// as shown on the admin ticker: 入队 (EnqueuedAt) → 开始处理 (StartedAt) →
// 响应结束 (EndedAt). Timestamps are unix milliseconds; a zero timestamp
// means the stage has not happened yet, which is what the frontend's live
// elapsed computation keys on.
type QueueFeedEntry struct {
	mu sync.Mutex
	// The fields are stamped by the request's own goroutine and read by the
	// snapshot marshaler — every access goes through e.mu.
	ID         uint64 `json:"id"`
	Scope      string `json:"scope"`
	TokenName  string `json:"tokenName"`
	TokenID    int    `json:"tokenId"`
	UserID     int    `json:"userId"`
	Model      string `json:"model"`
	EnqueuedAt int64  `json:"enqueuedAt"`
	StartedAt  int64  `json:"startedAt"`
	// Channel identity is stamped at END time (the channel is chosen during
	// the relay, not at the gate); zero/empty for rows that never dispatched.
	ChannelID   int    `json:"channelId"`
	ChannelName string `json:"channelName"`
	EndedAt     int64  `json:"endedAt"`
	// Outcome distinguishes how the request left the gate: "" while running,
	// "done" after a completed response, or a rejection reason
	// (timeout / client_gone / queue_full / queue_disabled).
	Outcome string `json:"outcome"`
}

// snapshot returns a locked copy of the entry for the feed reader.
func (e *QueueFeedEntry) snapshot() QueueFeedEntry {
	e.mu.Lock()
	defer e.mu.Unlock()
	return QueueFeedEntry{
		ID:          e.ID,
		Scope:       e.Scope,
		TokenName:   e.TokenName,
		TokenID:     e.TokenID,
		UserID:      e.UserID,
		Model:       e.Model,
		EnqueuedAt:  e.EnqueuedAt,
		StartedAt:   e.StartedAt,
		ChannelID:   e.ChannelID,
		ChannelName: e.ChannelName,
		EndedAt:     e.EndedAt,
		Outcome:     e.Outcome,
	}
}

// Running reports whether the entry still occupies the gate (queued or being
// processed) — the ticker computes its elapsed time live for these.
func (e *QueueFeedEntry) Running() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.EndedAt == 0
}

// QueueFeed is the fixed-capacity ring of recent request lifecycles. The
// per-request goroutine stamps its own entry (single writer per entry), the
// ring append/evict runs under the feed mutex, and the reader copies under
// both locks. No timers, no goroutines: the feed never runs anything by
// itself, so it cannot leak.
type QueueFeed struct {
	mu      sync.Mutex
	entries []*QueueFeedEntry // oldest → newest, capped at queueFeedCapacity
	nextID  atomic.Uint64
}

var defaultQueueFeed = newQueueFeed()

// DefaultQueueFeed returns the package-level feed. The request gate (writer)
// and the snapshot endpoint (reader) must use the same instance.
func DefaultQueueFeed() *QueueFeed {
	return defaultQueueFeed
}

func newQueueFeed() *QueueFeed {
	return &QueueFeed{}
}

// Enter records the request's arrival at the concurrency gate (入队) and
// returns the entry the caller carries through its lifecycle. The ring
// stores the POINTER so later stamps are visible to the reader; eviction
// drops the oldest pointer (fixed cap = fixed memory). The primary display
// scope is the first scope of the batch (the key:<id>:<model> bucket when a
// model axis exists, per buildScopes order).
// Enter records the request's arrival at the concurrency gate (入队) and
// returns the entry the caller carries through its lifecycle. The ring
// stores the POINTER so later stamps are visible to the reader; eviction
// drops the oldest pointer (fixed cap = fixed memory). The primary display
// scope is the first scope of the batch (the key:<id>:<model> bucket when a
// model axis exists, per buildScopes order).
func (f *QueueFeed) Enter(scopes []ScopeLimit, tokenID, userID int, model, tokenName string) *QueueFeedEntry {
	scope := ""
	if len(scopes) > 0 {
		scope = scopes[0].Scope.String()
	}
	entry := &QueueFeedEntry{
		ID:         f.nextID.Add(1),
		Scope:      scope,
		TokenName:  tokenName,
		TokenID:    tokenID,
		UserID:     userID,
		Model:      model,
		EnqueuedAt: time.Now().UnixMilli(),
	}
	f.mu.Lock()
	f.entries = append(f.entries, entry)
	if len(f.entries) > queueFeedCapacity {
		f.entries = f.entries[len(f.entries)-queueFeedCapacity:]
	}
	f.mu.Unlock()
	return entry
}

// MarkStarted stamps 开始处理 (the concurrency slot was granted and the
// request starts relaying). Idempotent via EndedAt? No — via StartedAt: the
// first stamp wins and a later stamp (queue retry re-entry) cannot rewind it.
func (f *QueueFeed) MarkStarted(entry *QueueFeedEntry) {
	if entry == nil {
		return
	}
	entry.mu.Lock()
	if entry.StartedAt == 0 {
		entry.StartedAt = time.Now().UnixMilli()
	}
	entry.mu.Unlock()
}

// MarkEnded stamps 响应结束 (or the rejection moment) and records the
// outcome plus, when the request dispatched to a channel, the channel
// identity for the 渠道 filter. Idempotent: an entry can only end once.
func (f *QueueFeed) MarkEnded(entry *QueueFeedEntry, outcome string, channelID int, channelName string) {
	if entry == nil {
		return
	}
	entry.mu.Lock()
	if entry.EndedAt == 0 {
		entry.EndedAt = time.Now().UnixMilli()
		entry.ChannelID = channelID
		entry.ChannelName = channelName
		entry.Outcome = outcome
	}
	entry.mu.Unlock()
}

// Snapshot returns locked copies of the ring, oldest → newest (the admin
// ticker renders newest last-entry first). The copy means the reader never
// races the writers and can never observe a partially stamped entry.
func (f *QueueFeed) Snapshot() []QueueFeedEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]QueueFeedEntry, len(f.entries))
	for i, entry := range f.entries {
		out[i] = entry.snapshot()
	}
	return out
}

// Reset clears the ring. Test-only setup/cleanup; production never calls it.
func (f *QueueFeed) Reset() {
	f.mu.Lock()
	f.entries = nil
	f.mu.Unlock()
}
