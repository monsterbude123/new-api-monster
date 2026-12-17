package concurrency

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The admin queue ticker's data source: a fixed-cap ring of per-request
// lifecycles (入队 → 开始处理 → 响应结束). Contract: newest kept (cap 50),
// stamps are visible to the snapshot reader, and the reader only ever sees
// locked copies.
func TestQueueFeedLifecycle(t *testing.T) {
	feed := newQueueFeed()

	entry := feed.Enter([]ScopeLimit{{Scope: ScopeKey("key:7:gpt-4o"), Limit: 2}}, 7, 1, "gpt-4o", "verify-token")
	require.EqualValues(t, 1, entry.ID, "ids are monotonic from 1")
	require.Zero(t, entry.StartedAt, "a fresh entry has not started processing")
	require.True(t, entry.Running(), "a fresh entry is still running")

	feed.MarkStarted(entry)
	require.NotZero(t, entry.StartedAt, "started stamps the processing time")
	require.True(t, entry.Running(), "started-but-not-ended still occupies the gate")

	feed.MarkEnded(entry, "done", 0, "")
	require.False(t, entry.Running())
	require.Equal(t, "done", entry.Outcome)

	// Idempotency: late stamps cannot overwrite the lifecycle.
	feed.MarkStarted(entry)
	feed.MarkEnded(entry, "timeout", 0, "")
	rows := feed.Snapshot()
	require.Len(t, rows, 1)
	assert.Zero(t, rows[0].EndedAt-entry.StartedAt, " stamps are frozen at the first end")
	assert.Equal(t, "done", rows[0].Outcome, "the first outcome wins")
}

func TestQueueFeedCapEvictsOldest(t *testing.T) {
	feed := newQueueFeed()
	for range queueFeedCapacity + 10 {
		e := feed.Enter(nil, 1, 1, "m", "")
		feed.MarkEnded(e, "done", 0, "")
	}

	rows := feed.Snapshot()
	require.Len(t, rows, queueFeedCapacity, "the ring never grows past the cap")
	// Oldest evicted: 60 entries went in, so the first survivor is id 11.
	assert.EqualValues(t, 11, rows[0].ID)
	assert.EqualValues(t, queueFeedCapacity+10, rows[len(rows)-1].ID)
}

func TestQueueFeedConcurrentWriters(t *testing.T) {
	feed := newQueueFeed()
	var wg sync.WaitGroup
	const writers = 20
	const perWriter = 10
	for range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range perWriter {
				e := feed.Enter([]ScopeLimit{{Scope: ScopeKey("key:1:m"), Limit: 0}}, 1, 1, "m", "")
				feed.MarkStarted(e)
				feed.MarkEnded(e, "done", 0, "")
			}
		}()
	}
	wg.Wait()

	rows := feed.Snapshot()
	require.Len(t, rows, queueFeedCapacity, "the ring caps at 50 under concurrent writes")
	// Index range: QueueFeedEntry embeds a sync.Mutex and vet flags copying
	// it into the loop variable, even though Snapshot already returns copies.
	for i := range rows {
		require.NotZero(t, rows[i].EnqueuedAt)
		require.Equal(t, "done", rows[i].Outcome)
	}
}
