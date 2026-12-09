package doubao_asr

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/realtimepipe"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// readWatchdog bounds every frame read in the tests; a watchdog firing is
// always a test failure, never part of an assertion.
const readWatchdog = 5 * time.Second

// doTimeout bounds waiting for DoResponse to return.
const doTimeout = 5 * time.Second

// ---------------------------------------------------------------------------
// Frame fixtures: raw JSON literals so byte-identical passthrough assertions
// compare the exact upstream wire forms (2026-12-09 real-session probe).
// ---------------------------------------------------------------------------

const doubaoSessionCreate = `{"type":"session.create","session":{"type":"transcription","audio":{"input":{"format":{"type":"pcm","rate":16000},"transcription":{"model":"seed-asr-realtime-2.0","delay":"high"},"turn_detection":{"type":"server_vad","silence_duration_ms":800}}}}}`

func doubaoAppendEvent(t *testing.T, pcm []byte) []byte {
	t.Helper()
	payload, err := common.Marshal(map[string]any{
		"type":  "input_audio_buffer.append",
		"audio": base64.StdEncoding.EncodeToString(pcm),
	})
	require.NoError(t, err)
	return payload
}

const (
	doubaoSessionCreated = `{"type":"session.created","session":{"id":"sess-test-1","type":"transcription"}}`
	doubaoSpeechStarted  = `{"type":"input_audio_buffer.speech_started"}`
	doubaoPartial1       = `{"type":"conversation.item.input_audio_transcription.partial","item_id":"item-1","content_index":0,"partial_transcript":"今天","usage":{"audio_duration_ms":1100}}`
	doubaoPartial2       = `{"type":"conversation.item.input_audio_transcription.partial","item_id":"item-1","content_index":0,"partial_transcript":"今天天气怎么样","usage":{"audio_duration_ms":5833}}`
	doubaoSpeechStopped  = `{"type":"input_audio_buffer.speech_stopped"}`
	doubaoCommitted      = `{"type":"input_audio_buffer.committed","item_id":"item-1"}`
	doubaoCompleted      = `{"type":"conversation.item.input_audio_transcription.completed","item_id":"item-1","content_index":0,"transcript":"今天天气怎么样？","usage":{"audio_duration_ms":14353}}`
	doubaoSessionClosed  = `{"type":"session.closed"}`
)

func doubaoServerEvent(t *testing.T, eventType string, usage any) []byte {
	t.Helper()
	payload, err := common.Marshal(map[string]any{"type": eventType, "usage": usage})
	require.NoError(t, err)
	return payload
}

func doubaoErrorEvent(t *testing.T, errType, code, message string) []byte {
	t.Helper()
	payload, err := common.Marshal(map[string]any{
		"type": "error",
		"error": map[string]any{
			"type":    errType,
			"code":    code,
			"message": message,
		},
	})
	require.NoError(t, err)
	return payload
}

// ---------------------------------------------------------------------------
// Fake peers: the upstream script and the protocol client, both on
// 127.0.0.1 with random ports.
// ---------------------------------------------------------------------------

// frameRecord is one captured WebSocket frame.
type frameRecord struct {
	Opcode  int
	Payload []byte
}

// frameRecorder captures frames thread-safely.
type frameRecorder struct {
	mu     sync.Mutex
	frames []frameRecord
}

func (r *frameRecorder) add(opcode int, payload []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.frames = append(r.frames, frameRecord{Opcode: opcode, Payload: append([]byte(nil), payload...)})
}

func (r *frameRecorder) all() []frameRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]frameRecord, len(r.frames))
	copy(out, r.frames)
	return out
}

// fakeUpstream is the scripted gateway-upstream: the script runs on the
// upgraded server-side connection and every frame the upstream receives is
// recorded for assertions.
type fakeUpstream struct {
	server   *httptest.Server
	wsURL    string
	received *frameRecorder
	scriptCh chan error
}

func newFakeUpstream(t *testing.T, script func(conn *websocket.Conn, received *frameRecorder) error) *fakeUpstream {
	t.Helper()
	fu := &fakeUpstream{received: &frameRecorder{}, scriptCh: make(chan error, 1)}
	upgrader := websocket.Upgrader{}
	fu.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		fu.scriptCh <- script(conn, fu.received)
	}))
	t.Cleanup(fu.server.Close)
	fu.wsURL = "ws" + strings.TrimPrefix(fu.server.URL, "http")
	return fu
}

// waitForScriptEnd asserts the upstream script observed the connection close.
func waitForScriptEnd(t *testing.T, fu *fakeUpstream) {
	t.Helper()
	select {
	case <-fu.scriptCh:
	case <-time.After(doTimeout):
		t.Fatal("fake upstream script did not end")
	}
}

// fakeClientPair stands in for the real WebSocket entry: the test drives
// pair.client like a Doubao ASR client and hands pair.gwConn to the adaptor
// through RelayInfo.ClientWs.
type fakeClientPair struct {
	server  *httptest.Server
	client  *websocket.Conn
	gwConn  *websocket.Conn
	release chan struct{}
}

func newFakeClientPair(t *testing.T) *fakeClientPair {
	t.Helper()
	pair := &fakeClientPair{release: make(chan struct{})}
	upgrader := websocket.Upgrader{}
	ready := make(chan *websocket.Conn, 1)
	pair.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		ready <- conn
		<-pair.release
		_ = conn.Close()
	}))
	t.Cleanup(pair.server.Close)
	t.Cleanup(func() { close(pair.release) })
	wsURL := "ws" + strings.TrimPrefix(pair.server.URL, "http")
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	pair.client = conn
	select {
	case pair.gwConn = <-ready:
	case <-time.After(doTimeout):
		t.Fatal("upgrade did not complete")
	}
	return pair
}

// tryReadFrame reads one frame with a watchdog so a missing frame fails the
// test instead of hanging it.
func tryReadFrame(conn *websocket.Conn) (frameRecord, error) {
	type readResult struct {
		rec frameRecord
		err error
	}
	ch := make(chan readResult, 1)
	go func() {
		op, data, err := conn.ReadMessage()
		ch <- readResult{rec: frameRecord{Opcode: op, Payload: data}, err: err}
	}()
	select {
	case r := <-ch:
		return r.rec, r.err
	case <-time.After(readWatchdog):
		return frameRecord{}, errors.New("read watchdog fired")
	}
}

func readFrame(t *testing.T, conn *websocket.Conn) frameRecord {
	t.Helper()
	rec, err := tryReadFrame(conn)
	require.NoError(t, err)
	return rec
}

func drainFrames(conn *websocket.Conn, received *frameRecorder) error {
	for {
		op, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		received.add(op, data)
	}
}

// ---------------------------------------------------------------------------
// Driving the adaptor directly (the settlement registry lives in service/).
// ---------------------------------------------------------------------------

type doResponseResult struct {
	usage any
	err   any
}

func runDoResponse(t *testing.T, info *relaycommon.RelayInfo) <-chan doResponseResult {
	t.Helper()
	done := make(chan doResponseResult, 1)
	go func() {
		adaptor := &Adaptor{}
		usage, apiErr := adaptor.DoResponse(nil, nil, info)
		done <- doResponseResult{usage: usage, err: apiErr}
	}()
	return done
}

func waitDoResponse(t *testing.T, done <-chan doResponseResult) doResponseResult {
	t.Helper()
	select {
	case res := <-done:
		return res
	case <-time.After(doTimeout):
		t.Fatal("DoResponse did not return")
		return doResponseResult{}
	}
}

func newDoubaoRelayInfo(client *websocket.Conn, target *websocket.Conn) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		ClientWs: client,
		TargetWs: target,
	}
}

// ---------------------------------------------------------------------------
// Table tests: tap, policy and error contract units.
// ---------------------------------------------------------------------------

func runTapFrames(t *testing.T, frames []realtimepipe.Frame) (dto.AsrUsage, bool, string) {
	t.Helper()
	tap := &doubaoUsageTap{}
	for _, frame := range frames {
		tap.OnTargetFrame(frame)
	}
	usage, seen := tap.Usage()
	return usage, seen, tap.Transcript()
}

// TestDoubaoUsageTapCumulativeMs covers the audio_duration_ms semantics: the
// millisecond total is cumulative and non-decreasing, so the latest
// observation wins and is never summed (D-05 semantics on the Doubao wire).
// The 14353 ms terminal value is the real-session probe's measured total.
func TestDoubaoUsageTapCumulativeMs(t *testing.T) {
	tests := []struct {
		name        string
		frames      []realtimepipe.Frame
		wantSeconds float64
		wantSource  string
		wantSeen    bool
	}{
		{
			name: "latest cumulative value replaces earlier ones, not summed",
			frames: []realtimepipe.Frame{
				{Opcode: websocket.TextMessage, Payload: []byte(doubaoSessionCreated)},
				{Opcode: websocket.TextMessage, Payload: []byte(doubaoPartial1)},
				{Opcode: websocket.TextMessage, Payload: []byte(doubaoPartial2)},
			},
			wantSeconds: 5.833,
			wantSource:  dto.AsrUsageSourceStream,
			wantSeen:    true,
		},
		{
			name: "completed terminal total 14353ms becomes 14.353s",
			frames: []realtimepipe.Frame{
				{Opcode: websocket.TextMessage, Payload: []byte(doubaoPartial1)},
				{Opcode: websocket.TextMessage, Payload: []byte(doubaoCompleted)},
			},
			wantSeconds: 14.353,
			wantSource:  dto.AsrUsageSourceStream,
			wantSeen:    true,
		},
		{
			name: "session.closed usage marks the final source",
			frames: []realtimepipe.Frame{
				{Opcode: websocket.TextMessage, Payload: doubaoServerEvent(t, doubaoEventTranscriptionPartial, map[string]any{"audio_duration_ms": 14353})},
				{Opcode: websocket.TextMessage, Payload: doubaoServerEvent(t, doubaoEventSessionClosed, map[string]any{"audio_duration_ms": 15000})},
			},
			wantSeconds: 15,
			wantSource:  dto.AsrUsageSourceFinal,
			wantSeen:    true,
		},
		{
			name: "negative duration clamps to zero (G-06-4)",
			frames: []realtimepipe.Frame{
				{Opcode: websocket.TextMessage, Payload: doubaoServerEvent(t, doubaoEventTranscriptionPartial, map[string]any{"audio_duration_ms": -500})},
			},
			wantSeconds: 0,
			wantSource:  dto.AsrUsageSourceStream,
			wantSeen:    true,
		},
		{
			name: "events without usage contribute nothing",
			frames: []realtimepipe.Frame{
				{Opcode: websocket.TextMessage, Payload: []byte(doubaoSessionCreated)},
				{Opcode: websocket.TextMessage, Payload: []byte(doubaoSpeechStarted)},
				{Opcode: websocket.TextMessage, Payload: []byte(doubaoSessionClosed)},
			},
			wantSeen: false,
		},
		{
			name: "binary and non-JSON frames ignored",
			frames: []realtimepipe.Frame{
				{Opcode: websocket.BinaryMessage, Payload: []byte{0x01, 0x02}},
				{Opcode: websocket.TextMessage, Payload: []byte("not protocol json")},
			},
			wantSeen: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			usage, seen, _ := runTapFrames(t, tt.frames)
			require.Equal(t, tt.wantSeen, seen)
			assert.Equal(t, tt.wantSeconds, usage.DurationSeconds)
			assert.Equal(t, tt.wantSource, usage.Source)
		})
	}
}

// TestDoubaoTapTranscriptCollection covers the completed-transcript
// collection: the latest completed transcript wins, partial transcripts are
// never collected, and events without one keep the previous value.
func TestDoubaoTapTranscriptCollection(t *testing.T) {
	usage, seen, transcript := runTapFrames(t, []realtimepipe.Frame{
		{Opcode: websocket.TextMessage, Payload: []byte(doubaoPartial1)},
		{Opcode: websocket.TextMessage, Payload: []byte(doubaoCompleted)},
	})
	require.True(t, seen)
	assert.Equal(t, 14.353, usage.DurationSeconds)
	assert.Equal(t, "今天天气怎么样？", transcript)

	_, _, transcript = runTapFrames(t, []realtimepipe.Frame{
		{Opcode: websocket.TextMessage, Payload: []byte(doubaoCompleted)},
		{Opcode: websocket.TextMessage, Payload: doubaoServerEvent(t, doubaoEventTranscriptionPartial, map[string]any{"audio_duration_ms": 1100})},
	})
	assert.Equal(t, "今天天气怎么样？", transcript, "a partial event after a completed one must not overwrite the collection")

	_, _, transcript = runTapFrames(t, []realtimepipe.Frame{
		{Opcode: websocket.TextMessage, Payload: []byte(doubaoPartial1)},
	})
	assert.Empty(t, transcript, "partial transcripts are never collected")
}

// TestDoubaoFramePolicyPassthrough pins the zero-validation passthrough: the
// Doubao server owns protocol validation, so every client frame — session
// setup JSON events, audio append events, binary, garbage — is forwarded
// byte-identical with no rejection.
func TestDoubaoFramePolicyPassthrough(t *testing.T) {
	policy := &doubaoFramePolicy{}
	append1 := doubaoAppendEvent(t, []byte{0x01, 0x02, 0x03})
	append2 := doubaoAppendEvent(t, make([]byte, 960))
	binary := []byte{0xDE, 0xAD, 0xBE, 0xEF}
	garbage := []byte("this is not protocol json")

	tests := []struct {
		name  string
		frame realtimepipe.Frame
	}{
		{"session.create event", realtimepipe.Frame{Opcode: websocket.TextMessage, Payload: []byte(doubaoSessionCreate)}},
		{"audio append event", realtimepipe.Frame{Opcode: websocket.TextMessage, Payload: append1}},
		{"second audio append event", realtimepipe.Frame{Opcode: websocket.TextMessage, Payload: append2}},
		{"binary frame", realtimepipe.Frame{Opcode: websocket.BinaryMessage, Payload: binary}},
		{"non-JSON text", realtimepipe.Frame{Opcode: websocket.TextMessage, Payload: garbage}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := policy.OnClientFrame(tt.frame)
			require.NoError(t, err)
			assert.Equal(t, tt.frame.Opcode, out.Opcode)
			assert.Equal(t, tt.frame.Payload, out.Payload)
		})
	}
}

// TestDoubaoErrorMapping covers the six-category mapping on both error
// sources: upstream error events (classified from the upstream error type,
// unknown types fail safe) and pipe-terminal failures, plus the synthesized
// gateway error frame shape.
func TestDoubaoErrorMapping(t *testing.T) {
	tests := []struct {
		name    string
		errType string
		want    string
	}{
		{"authentication", "authentication_error", doubaoErrInvalidAuthorization},
		{"rate limited", "rate_limit_exceeded", doubaoErrRateLimited},
		{"throttled", "throttled", doubaoErrRateLimited},
		{"quota", "quota_exceeded", doubaoErrInsufficientQuota},
		{"insufficient balance", "insufficient_balance", doubaoErrInsufficientQuota},
		{"timeout", "timeout_error", doubaoErrTimeout},
		{"invalid request", "invalid_request_error", doubaoErrInvalidParameter},
		{"server error fails safe", "server_error", doubaoErrUpstreamUnavailable},
		{"unknown type fails safe", "something_novel", doubaoErrUpstreamUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, classifyDoubaoUpstreamError(tt.errType))
		})
	}

	kindTests := []struct {
		name string
		err  error
		want string
	}{
		{"idle timeout", realtimepipe.ErrIdleTimeout, doubaoErrTimeout},
		{"max duration", realtimepipe.ErrMaxDuration, doubaoErrTimeout},
		{"wrapped sentinel", fmt.Errorf("read from upstream failed: %w", realtimepipe.ErrIdleTimeout), doubaoErrTimeout},
		{"frame too large", realtimepipe.ErrFrameTooLarge, doubaoErrRateLimited},
		{"upstream byte limit", realtimepipe.ErrUpstreamByteLimit, doubaoErrRateLimited},
		{"downstream byte limit", realtimepipe.ErrDownstreamByteLimit, doubaoErrRateLimited},
		{"unknown transport failure", errors.New("boom"), doubaoErrUpstreamUnavailable},
	}
	for _, tt := range kindTests {
		t.Run("pipe/"+tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, doubaoErrorKind(tt.err))
		})
	}

	t.Run("error frame template", func(t *testing.T) {
		frame := buildDoubaoErrorFrame(doubaoErrTimeout, "idle timeout exceeded")
		assert.Equal(t, websocket.TextMessage, frame.Opcode)
		var wire struct {
			Type  string `json:"type"`
			Error struct {
				Type    string `json:"type"`
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		require.NoError(t, common.Unmarshal(frame.Payload, &wire))
		assert.Equal(t, doubaoEventError, wire.Type)
		assert.Equal(t, doubaoErrTimeout, wire.Error.Type)
		assert.Equal(t, doubaoErrTimeout, wire.Error.Code)
		assert.Equal(t, "idle timeout exceeded", wire.Error.Message)
	})
}

// ---------------------------------------------------------------------------
// Integration: fake upstream replay of the real-session frame form.
// ---------------------------------------------------------------------------

// TestIntegrationDoubaoFullSession replays the real-session sequence:
// session.create → session.created → speech_started → partial×N
// (partial_transcript rolling, audio_duration_ms non-decreasing) →
// speech_stopped → committed → completed (transcript finalized) →
// session.closed. It asserts byte-identical passthrough both directions, no
// lost transcription text, and the final DurationSeconds.
func TestIntegrationDoubaoFullSession(t *testing.T) {
	audio1 := make([]byte, 960)  // 30ms of silence at 16kHz PCM16
	audio2 := make([]byte, 3200) // 100ms
	audio3 := make([]byte, 6400) // 200ms
	audio4 := make([]byte, 320)
	append1 := doubaoAppendEvent(t, audio1)
	append2 := doubaoAppendEvent(t, audio2)
	append3 := doubaoAppendEvent(t, audio3)
	append4 := doubaoAppendEvent(t, audio4)

	script := func(conn *websocket.Conn, received *frameRecorder) error {
		for {
			op, data, err := conn.ReadMessage()
			if err != nil {
				return err
			}
			received.add(op, data)
			switch len(received.all()) {
			case 1: // session.create received
				_ = conn.WriteMessage(websocket.TextMessage, []byte(doubaoSessionCreated))
			case 2: // first audio append received, VAD picks up speech
				_ = conn.WriteMessage(websocket.TextMessage, []byte(doubaoSpeechStarted))
				_ = conn.WriteMessage(websocket.TextMessage, []byte(doubaoPartial1))
			case 3: // speech continues
				_ = conn.WriteMessage(websocket.TextMessage, []byte(doubaoPartial2))
			case 4: // silence detected, utterance finalized
				_ = conn.WriteMessage(websocket.TextMessage, []byte(doubaoSpeechStopped))
				_ = conn.WriteMessage(websocket.TextMessage, []byte(doubaoCommitted))
				_ = conn.WriteMessage(websocket.TextMessage, []byte(doubaoCompleted))
			case 5: // trailing audio, then the server closes the session
				_ = conn.WriteMessage(websocket.TextMessage, []byte(doubaoSessionClosed))
				_ = conn.WriteControl(websocket.CloseMessage,
					websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
				return drainFrames(conn, received)
			}
		}
	}
	fu := newFakeUpstream(t, script)
	pair := newFakeClientPair(t)

	target, _, err := websocket.DefaultDialer.Dial(fu.wsURL, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = target.Close() })

	done := runDoResponse(t, newDoubaoRelayInfo(pair.gwConn, target))

	require.NoError(t, pair.client.WriteMessage(websocket.TextMessage, []byte(doubaoSessionCreate)))
	require.Equal(t, doubaoSessionCreated, string(readFrame(t, pair.client).Payload))

	require.NoError(t, pair.client.WriteMessage(websocket.TextMessage, append1))
	require.Equal(t, doubaoSpeechStarted, string(readFrame(t, pair.client).Payload))
	require.Equal(t, doubaoPartial1, string(readFrame(t, pair.client).Payload))

	require.NoError(t, pair.client.WriteMessage(websocket.TextMessage, append2))
	require.Equal(t, doubaoPartial2, string(readFrame(t, pair.client).Payload))

	require.NoError(t, pair.client.WriteMessage(websocket.TextMessage, append3))
	require.Equal(t, doubaoSpeechStopped, string(readFrame(t, pair.client).Payload))
	require.Equal(t, doubaoCommitted, string(readFrame(t, pair.client).Payload))
	require.Equal(t, doubaoCompleted, string(readFrame(t, pair.client).Payload))

	require.NoError(t, pair.client.WriteMessage(websocket.TextMessage, append4))
	require.Equal(t, doubaoSessionClosed, string(readFrame(t, pair.client).Payload))

	// The upstream said goodbye with a close frame after session.closed.
	_, err = tryReadFrame(pair.client)
	var closeErr *websocket.CloseError
	require.ErrorAs(t, err, &closeErr)

	res := waitDoResponse(t, done)
	require.Nil(t, res.err)
	usage, ok := res.usage.(*dto.AsrUsage)
	require.True(t, ok)
	assert.Equal(t, 14.353, usage.DurationSeconds, "14353ms cumulative total, latest-wins")
	assert.Equal(t, dto.AsrUsageSourceStream, usage.Source)

	// Upstream saw every client frame byte-identical.
	received := fu.received.all()
	require.Len(t, received, 5)
	require.Equal(t, websocket.TextMessage, received[0].Opcode)
	assert.Equal(t, doubaoSessionCreate, string(received[0].Payload))
	require.Equal(t, websocket.TextMessage, received[1].Opcode)
	assert.Equal(t, append1, received[1].Payload)
	assert.Equal(t, append2, received[2].Payload)
	assert.Equal(t, append3, received[3].Payload)
	assert.Equal(t, append4, received[4].Payload)

	waitForScriptEnd(t, fu)
}

// TestIntegrationDoubaoUpstreamError covers the upstream error-event path:
// the tap routes it through the pipe's gateway-error seam, the client
// receives the synthesized six-category error frame (not the raw upstream
// event), and the session winds down.
func TestIntegrationDoubaoUpstreamError(t *testing.T) {
	upstreamError := doubaoErrorEvent(t, "invalid_request_error", "model_not_found", "the requested model is not available")

	script := func(conn *websocket.Conn, received *frameRecorder) error {
		op, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		received.add(op, data)
		_ = conn.WriteMessage(websocket.TextMessage, []byte(doubaoSessionCreated))
		_ = conn.WriteMessage(websocket.TextMessage, upstreamError)
		// A well-behaved upstream says goodbye with a close frame.
		_ = conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
		return drainFrames(conn, received)
	}
	fu := newFakeUpstream(t, script)
	pair := newFakeClientPair(t)

	target, _, err := websocket.DefaultDialer.Dial(fu.wsURL, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = target.Close() })

	done := runDoResponse(t, newDoubaoRelayInfo(pair.gwConn, target))

	require.NoError(t, pair.client.WriteMessage(websocket.TextMessage, []byte(doubaoSessionCreate)))
	require.Equal(t, doubaoSessionCreated, string(readFrame(t, pair.client).Payload))

	// The client receives the synthesized gateway error frame, not the raw
	// upstream error event.
	rec := readFrame(t, pair.client)
	var wire struct {
		Type  string `json:"type"`
		Error struct {
			Type    string `json:"type"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, common.Unmarshal(rec.Payload, &wire))
	assert.Equal(t, doubaoEventError, wire.Type)
	assert.Equal(t, doubaoErrInvalidParameter, wire.Error.Type)
	assert.Equal(t, doubaoErrInvalidParameter, wire.Error.Code)
	assert.Equal(t, "the requested model is not available", wire.Error.Message)

	_, err = tryReadFrame(pair.client)
	var closeErr *websocket.CloseError
	require.ErrorAs(t, err, &closeErr)

	res := waitDoResponse(t, done)
	require.Nil(t, res.err, "an adaptor-emitted shutdown ends Run with nil")
	usage, ok := res.usage.(*dto.AsrUsage)
	require.True(t, ok)
	assert.Empty(t, usage.Source)

	waitForScriptEnd(t, fu)
}
