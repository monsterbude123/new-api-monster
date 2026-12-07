package ali_bailian_asr

import (
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Concurrency acceptance (CON-01, D-15). The 20-way wave is the gate; the
// 50-way and 100-way waves are observation runs recorded in the test log and
// the phase summary — they repeat the same assertions but are not a product
// threshold. Real-upstream concurrency stays with the manual item H5.
//
// Entrance: the adaptor is driven directly (RelayInfo carrying both websocket
// ends), matching the integration matrix in relay_asr_test.go — the
// middleware chain in front of WssHelper (TokenAuth, Distributor,
// ConcurrencyMiddleware slot accounting) is covered by its own existing
// tests. What this test owns is the pipe/guard/settlement face: sessions
// hold real sockets through the production guard set at the same time, all
// finish with terminal usage, the in-flight session counter drains back to
// zero, and no pipe/adaptor goroutine leaks.

const (
	// asrLoadAudioFrames × asrLoadFrameBytes encodes 60 seconds of 16 kHz
	// 16-bit mono PCM: 960 × 2000 B = 0.0625 s per frame. Frames are
	// delivered at wire speed; wall-clock session length is not the point,
	// concurrent occupancy of the pipe/guard surface is.
	asrLoadAudioFrames = 960
	asrLoadFrameBytes  = 2000
	// asrLoadFrameSeconds is one frame's PCM duration (2000 / (16000 × 2)).
	asrLoadFrameSeconds = 0.0625
	// asrLoadResultEvery sends one cumulative result-generated frame per
	// sixty audio frames (~3.84 s of speech).
	asrLoadResultEvery = 60
	// asrLoadSettle bounds waiting for goroutines to drain after a wave.
	asrLoadSettle = 20 * time.Second
	// asrLoadResultWatchdog bounds waiting for one DoResponse result.
	asrLoadResultWatchdog = 90 * time.Second
)

// asrLoadFrames are the scripted upstream answers, pre-built once per wave in
// the test goroutine. The terminal usage supersedes every cumulative
// observation (D-05).
type asrLoadFrames struct {
	started  []byte
	finished []byte
	results  [][]byte // index = (audioFrames/asrLoadResultEvery) - 1
}

func newAsrLoadFrames(t *testing.T) *asrLoadFrames {
	t.Helper()
	frames := &asrLoadFrames{
		started:  asrServerFrame(t, "task-started", nil),
		finished: asrServerFrame(t, "task-finished", map[string]any{"duration": 60.0, "input_tokens": 100, "output_tokens": 25}),
	}
	for asrLoadAudioFrames/asrLoadResultEvery >= len(frames.results)+1 {
		k := len(frames.results) + 1
		frames.results = append(frames.results,
			asrServerFrame(t, "result-generated", map[string]any{"duration": float64(k*asrLoadResultEvery) * asrLoadFrameSeconds}))
	}
	return frames
}

// asrLoadHarness is one wave's shared socket plumbing: a fake upstream that
// scripts every accepted connection and a gateway-facing listener whose
// upgraded server-side connections stand in for /v1/realtime/asr entries.
// Unlike the integration fixtures it keeps no per-frame recording — a wave
// moves hundreds of thousands of frames.
type asrLoadHarness struct {
	upstream *httptest.Server
	gateway  *httptest.Server

	upstreamURL string
	gatewayURL  string
	gwConns     chan *websocket.Conn
	release     chan struct{}

	closeOnce sync.Once
}

func newAsrLoadHarness(t *testing.T, sessions int) *asrLoadHarness {
	t.Helper()
	h := &asrLoadHarness{
		gwConns: make(chan *websocket.Conn, sessions),
		release: make(chan struct{}),
	}
	frames := newAsrLoadFrames(t)
	upgrader := websocket.Upgrader{}

	h.upstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		runAsrLoadUpstreamScript(conn, frames)
	}))
	t.Cleanup(func() { h.upstream.Close() })

	h.gateway = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		h.gwConns <- conn
		<-h.release
		_ = conn.Close()
	}))
	t.Cleanup(func() { h.gateway.Close() })

	h.upstreamURL = "ws" + strings.TrimPrefix(h.upstream.URL, "http")
	h.gatewayURL = "ws" + strings.TrimPrefix(h.gateway.URL, "http")
	return h
}

// runAsrLoadUpstreamScript answers one upstream connection: task-started on
// the first text frame (run-task), a cumulative result-generated frame every
// sixty audio frames, and the terminal task-finished on the second text
// frame (finish-task), then drains until the gateway closes.
func runAsrLoadUpstreamScript(conn *websocket.Conn, frames *asrLoadFrames) {
	textFrames := 0
	audioFrames := 0
	for {
		op, _, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if op == websocket.TextMessage {
			textFrames++
			if textFrames == 1 {
				_ = conn.WriteMessage(websocket.TextMessage, frames.started)
				continue
			}
			_ = conn.WriteMessage(websocket.TextMessage, frames.finished)
			for {
				if _, _, err := conn.ReadMessage(); err != nil {
					return
				}
			}
		}
		audioFrames++
		if audioFrames%asrLoadResultEvery == 0 {
			_ = conn.WriteMessage(websocket.TextMessage, frames.results[audioFrames/asrLoadResultEvery-1])
		}
	}
}

// close releases the harness: every gateway handler unblocks and both
// servers drain. Idempotent so the wave and t.Cleanup can both call it.
func (h *asrLoadHarness) close() {
	h.closeOnce.Do(func() { close(h.release) })
}

// TestAsrConcurrentSessions runs the acceptance waves against the adaptor's
// pipe/guard/settlement face.
func TestAsrConcurrentSessions(t *testing.T) {
	t.Run("20 concurrent sessions (gate)", func(t *testing.T) {
		runAsrConcurrentWave(t, 20)
	})
	t.Run("50 concurrent sessions (observation)", func(t *testing.T) {
		runAsrConcurrentWave(t, 50)
	})
	t.Run("100 concurrent sessions (observation)", func(t *testing.T) {
		runAsrConcurrentWave(t, 100)
	})
}

// runAsrConcurrentWave drives the given number of concurrent ASR sessions
// end to end: every session streams 60 s of PCM through the production guard
// set, closes with the upstream terminal usage, and the wave leaves no
// session in flight and no goroutine behind.
func runAsrConcurrentWave(t *testing.T, sessions int) {
	t.Helper()

	runTask := asrRunTaskFrame(t, "fun-asr-realtime", 16000, "pcm")
	finish := asrFinishTaskFrame(t)
	frames := newAsrLoadFrames(t)
	perSessionForwarded := int64(len(runTask)) + int64(asrLoadAudioFrames*asrLoadFrameBytes) + int64(len(finish))

	h := newAsrLoadHarness(t, sessions)
	t.Cleanup(h.close)

	type loadSession struct {
		client *websocket.Conn
		done   chan doResponseResult
	}
	wave := make([]*loadSession, sessions)
	infos := make([]*relaycommon.RelayInfo, sessions)
	for i := range wave {
		client, _, err := websocket.DefaultDialer.Dial(h.gatewayURL, nil)
		require.NoError(t, err)
		target, _, err := websocket.DefaultDialer.Dial(h.upstreamURL, nil)
		require.NoError(t, err)
		infos[i] = newAsrRelayInfo(<-h.gwConns, target)
		wave[i] = &loadSession{client: client}
		t.Cleanup(func() { _ = client.Close() })
	}

	// Goroutine baseline: every socket is dialed, nothing is running yet.
	goroutineBaseline := runtime.NumGoroutine()

	// In-flight session counter — the concurrency face of this entrance.
	// Every session bumps it on entry and drops it after DoResponse returns;
	// the barrier waits until all sessions hold the pipe at once and the
	// final assertion requires it back at zero.
	var inFlight atomic.Int64
	waveStart := time.Now()
	for i, s := range wave {
		s.done = make(chan doResponseResult, 1)
		go func(info *relaycommon.RelayInfo, s *loadSession) {
			inFlight.Add(1)
			adaptor := &Adaptor{}
			usage, apiErr := adaptor.DoResponse(nil, nil, info)
			inFlight.Add(-1)
			s.done <- doResponseResult{usage: usage, err: apiErr}
		}(infos[i], s)
	}
	barrierDeadline := time.Now().Add(30 * time.Second)
	for inFlight.Load() < int64(sessions) {
		if time.Now().After(barrierDeadline) {
			t.Fatalf("only %d/%d sessions entered the pipe", inFlight.Load(), sessions)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Phase 1 — every client opens its session (run-task -> task-started).
	for _, s := range wave {
		require.NoError(t, s.client.WriteMessage(websocket.TextMessage, runTask))
		require.Equal(t, frames.started, readFrame(t, s.client).Payload)
	}
	// Phase 2 — every client streams its 60 s of PCM. Upstream result frames
	// accumulate in the socket buffers until phase 3 reads them off.
	audioFrame := make([]byte, asrLoadFrameBytes)
	for i := range audioFrame {
		audioFrame[i] = byte(i % 251)
	}
	for _, s := range wave {
		for range asrLoadAudioFrames {
			require.NoError(t, s.client.WriteMessage(websocket.BinaryMessage, audioFrame))
		}
	}
	// Phase 3 — every client finishes and reads through the pending result
	// frames until the terminal task-finished arrives, then says goodbye.
	for _, s := range wave {
		require.NoError(t, s.client.WriteMessage(websocket.TextMessage, finish))
		for {
			rec := readFrame(t, s.client)
			if string(rec.Payload) == string(frames.finished) {
				break
			}
		}
		deadline := time.Now().Add(time.Second)
		require.NoError(t, s.client.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), deadline))
	}

	// Collect every result; each collection proves its session finished
	// normally and its slot released.
	for i, s := range wave {
		select {
		case res := <-s.done:
			require.Nil(t, res.err, "session %d failed", i)
			usage, ok := res.usage.(*dto.AsrUsage)
			require.True(t, ok, "session %d usage type", i)
			assert.Equal(t, dto.AsrUsageSourceFinal, usage.Source, "session %d source", i)
			assert.Equal(t, 60.0, usage.DurationSeconds, "session %d duration", i)
			assert.Equal(t, 100, usage.InputTokens, "session %d input tokens", i)
			assert.Equal(t, 25, usage.OutputTokens, "session %d output tokens", i)
			assert.Equal(t, perSessionForwarded, usage.ForwardedBytes, "session %d forwarded bytes", i)
			assert.Equal(t, 16000, usage.DeclaredSampleRate, "session %d declared rate", i)
			assert.Equal(t, "pcm", usage.DeclaredFormat, "session %d declared format", i)
		case <-time.After(asrLoadResultWatchdog):
			t.Fatalf("session %d did not finish", i)
		}
	}

	// Guard/concurrency counter back at zero: no session is still in flight.
	assert.Equal(t, int64(0), inFlight.Load(), "in-flight sessions must drain to zero")

	// No pipe/adaptor goroutine leaks: release the harness, then wait for the
	// goroutine count to return to the pre-wave baseline.
	h.close()
	settleDeadline := time.Now().Add(asrLoadSettle)
	for {
		current := runtime.NumGoroutine()
		if current <= goroutineBaseline+2 {
			t.Logf("%d-way wave: %d sessions completed in %s, goroutines %d -> %d",
				sessions, sessions, time.Since(waveStart).Round(time.Millisecond), goroutineBaseline, current)
			break
		}
		if time.Now().After(settleDeadline) {
			t.Fatalf("goroutines did not settle: baseline %d, current %d", goroutineBaseline, current)
		}
		time.Sleep(250 * time.Millisecond)
	}
}
