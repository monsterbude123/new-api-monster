package ali_bailian_asr

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/wsmanager"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/realtimepipe"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"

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
// Frame fixtures
// ---------------------------------------------------------------------------

func asrRunTaskFrame(t *testing.T, model string, sampleRate float64, format string) []byte {
	t.Helper()
	payload, err := common.Marshal(map[string]any{
		"header":  map[string]any{"action": "run-task", "task_id": "task-gw-1", "streaming": "out"},
		"payload": map[string]any{"model": model, "task_group": "audio", "task": "asr", "function": "recognition", "task_parameters": map[string]any{"sample_rate": sampleRate, "format": format}, "input": map[string]any{}},
	})
	require.NoError(t, err)
	return payload
}

func asrFinishTaskFrame(t *testing.T) []byte {
	t.Helper()
	payload, err := common.Marshal(map[string]any{
		"header":  map[string]any{"action": "finish-task", "task_id": "task-gw-1", "streaming": "in"},
		"payload": map[string]any{"input": map[string]any{}},
	})
	require.NoError(t, err)
	return payload
}

func asrServerFrame(t *testing.T, event string, usage any) []byte {
	t.Helper()
	payload, err := common.Marshal(map[string]any{
		"header":  map[string]any{"task_id": "task-gw-1", "event": event, "error_code": "", "error_message": ""},
		"payload": map[string]any{"output": nil, "usage": usage},
	})
	require.NoError(t, err)
	return payload
}

func asrFailedFrame(t *testing.T) []byte {
	t.Helper()
	payload, err := common.Marshal(map[string]any{
		"header":  map[string]any{"task_id": "task-gw-1", "event": "task-failed", "error_code": "Model.NotFound", "error_message": "model not found"},
		"payload": map[string]any{"output": nil, "usage": nil},
	})
	require.NoError(t, err)
	return payload
}

func asrHeartbeatFrame(t *testing.T, usage any) []byte {
	t.Helper()
	payload, err := common.Marshal(map[string]any{
		"header":  map[string]any{"task_id": "task-gw-1", "event": "result-generated"},
		"payload": map[string]any{"output": map[string]any{"sentence": map[string]any{"heartbeat": true}}, "usage": usage},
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
// pair.client like an ASR client and hands pair.gwConn to the adaptor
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

// ---------------------------------------------------------------------------
// Driving the adaptor directly.
//
// NOTE: the integration cases deliberately drive adaptor.DoResponse instead
// of going through relay.WssHelper. WssHelper hard-asserts usage to be
// *dto.RealtimeUsage, which panics on *dto.AsrUsage; the settlement registry
// (plan 06-03) takes that over. Driving DoResponse directly is the planned
// intermediate state of this batch.
// ---------------------------------------------------------------------------

type doResponseResult struct {
	usage any
	err   *types.NewAPIError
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

func newAsrRelayInfo(client *websocket.Conn, target *websocket.Conn) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		ClientWs: client,
		TargetWs: target,
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "fun-asr-upstream-mapped",
		},
	}
}

// swapAsrGuards substitutes the guard set DoResponse applies.
func swapAsrGuards(t *testing.T, guards realtimepipe.Guards) {
	t.Helper()
	previous := asrGuardConfig
	asrGuardConfig = func() realtimepipe.Guards { return guards }
	t.Cleanup(func() { asrGuardConfig = previous })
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

// drainFrames reads until the connection closes, recording every frame.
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
// Table tests: tap and policy units.
// ---------------------------------------------------------------------------

func runTapFrames(t *testing.T, frames []realtimepipe.Frame) (dto.AsrUsage, bool) {
	t.Helper()
	tap := &asrUsageTap{}
	for _, frame := range frames {
		tap.OnTargetFrame(frame)
	}
	return tap.Usage()
}

// TestAsrUsageTapFinalValue covers the terminal-frame override: a usage on
// the finished event supersedes every earlier observation, while a null
// usage keeps the latest tracked value (D-05, both upstream shapes).
func TestAsrUsageTapFinalValue(t *testing.T) {
	tests := []struct {
		name     string
		frames   []realtimepipe.Frame
		want     dto.AsrUsage
		wantSeen bool
	}{
		{
			name: "terminal usage overrides latest",
			frames: []realtimepipe.Frame{
				{Opcode: websocket.TextMessage, Payload: asrServerFrame(t, "task-started", nil)},
				{Opcode: websocket.TextMessage, Payload: asrServerFrame(t, "result-generated", map[string]any{"duration": 1.0})},
				{Opcode: websocket.TextMessage, Payload: asrServerFrame(t, "result-generated", map[string]any{"duration": 2.5})},
				{Opcode: websocket.TextMessage, Payload: asrServerFrame(t, "task-finished", map[string]any{"input_tokens": 120, "output_tokens": 30})},
			},
			want:     dto.AsrUsage{DurationSeconds: 2.5, InputTokens: 120, OutputTokens: 30, Source: dto.AsrUsageSourceFinal},
			wantSeen: true,
		},
		{
			name: "terminal null usage keeps latest",
			frames: []realtimepipe.Frame{
				{Opcode: websocket.TextMessage, Payload: asrServerFrame(t, "result-generated", map[string]any{"duration": 4.5})},
				{Opcode: websocket.TextMessage, Payload: asrServerFrame(t, "task-finished", nil)},
			},
			want:     dto.AsrUsage{DurationSeconds: 4.5, Source: dto.AsrUsageSourceStream},
			wantSeen: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			usage, seen := runTapFrames(t, tt.frames)
			require.Equal(t, tt.wantSeen, seen)
			assert.Equal(t, tt.want, usage)
		})
	}
}

// TestAsrUsageTapLatestReplace covers the cumulative tracking: a usage frame
// replaces the tracked value instead of adding to it.
func TestAsrUsageTapLatestReplace(t *testing.T) {
	usage, seen := runTapFrames(t, []realtimepipe.Frame{
		{Opcode: websocket.TextMessage, Payload: asrServerFrame(t, "result-generated", map[string]any{"duration": 1.0, "input_tokens": 5, "output_tokens": 1})},
		{Opcode: websocket.TextMessage, Payload: asrServerFrame(t, "result-generated", map[string]any{"duration": 2.0, "input_tokens": 9, "output_tokens": 4})},
	})
	require.True(t, seen)
	assert.Equal(t, dto.AsrUsage{DurationSeconds: 2.0, InputTokens: 9, OutputTokens: 4, Source: dto.AsrUsageSourceStream}, usage)

	usage, seen = runTapFrames(t, []realtimepipe.Frame{
		{Opcode: websocket.TextMessage, Payload: asrServerFrame(t, "task-started", nil)},
		{Opcode: websocket.TextMessage, Payload: asrServerFrame(t, "task-finished", nil)},
	})
	assert.False(t, seen)
	assert.Equal(t, dto.AsrUsage{}, usage)
}

// TestAsrUsageTapSkipsHeartbeat covers heartbeat and non-text frames
// contributing nothing to the tracked usage.
func TestAsrUsageTapSkipsHeartbeat(t *testing.T) {
	tests := []struct {
		name   string
		frames []realtimepipe.Frame
	}{
		{
			name: "heartbeat without usage",
			frames: []realtimepipe.Frame{
				{Opcode: websocket.TextMessage, Payload: asrHeartbeatFrame(t, nil)},
			},
		},
		{
			name: "heartbeat with usage still skipped",
			frames: []realtimepipe.Frame{
				{Opcode: websocket.TextMessage, Payload: asrHeartbeatFrame(t, map[string]any{"duration": 9.9})},
			},
		},
		{
			name: "binary frame ignored",
			frames: []realtimepipe.Frame{
				{Opcode: websocket.BinaryMessage, Payload: []byte{0x01, 0x02}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			usage, seen := runTapFrames(t, tt.frames)
			assert.False(t, seen)
			assert.Equal(t, dto.AsrUsage{}, usage)
		})
	}
}

// TestAsrPolicyRunTaskWhitelist covers the single-frame rewrite contract:
// run-task gets the parameter whitelist and the model overwrite, everything
// else passes byte-identical.
func TestAsrPolicyRunTaskWhitelist(t *testing.T) {
	newPolicy := func(upstreamModel string) *asrFramePolicy {
		return &asrFramePolicy{upstreamModel: upstreamModel, session: &asrSession{}}
	}
	binary := []byte{0xDE, 0xAD, 0xBE, 0xEF, 0x00, 0x01}
	garbage := []byte("this is not protocol json")

	tests := []struct {
		name    string
		policy  *asrFramePolicy
		frame   realtimepipe.Frame
		wantErr bool
		inspect func(t *testing.T, out realtimepipe.Frame)
	}{
		{
			name:   "valid run-task overwrites model and keeps the rest",
			policy: newPolicy("fun-asr-upstream-mapped"),
			frame:  realtimepipe.Frame{Opcode: websocket.TextMessage, Payload: asrRunTaskFrame(t, "client-visible-model", 16000, "pcm")},
			inspect: func(t *testing.T, out realtimepipe.Frame) {
				var payload map[string]any
				require.NoError(t, common.Unmarshal(out.Payload, &payload))
				assert.Equal(t, "fun-asr-upstream-mapped", payload["payload"].(map[string]any)["model"])
				assert.Equal(t, "task-gw-1", payload["header"].(map[string]any)["task_id"])
				params := payload["payload"].(map[string]any)["task_parameters"].(map[string]any)
				assert.Equal(t, float64(16000), params["sample_rate"])
				assert.Equal(t, "pcm", params["format"])
			},
		},
		{
			name:    "sample rate below floor rejected",
			policy:  newPolicy("fun-asr-upstream-mapped"),
			frame:   realtimepipe.Frame{Opcode: websocket.TextMessage, Payload: asrRunTaskFrame(t, "client-visible-model", 4000, "pcm")},
			wantErr: true,
		},
		{
			name:   "missing sample rate rejected",
			policy: newPolicy("fun-asr-upstream-mapped"),
			frame: realtimepipe.Frame{Opcode: websocket.TextMessage, Payload: func() []byte {
				payload, err := common.Marshal(map[string]any{
					"header":  map[string]any{"action": "run-task", "task_id": "task-gw-1"},
					"payload": map[string]any{"model": "m", "task_parameters": map[string]any{"format": "pcm"}},
				})
				require.NoError(t, err)
				return payload
			}()},
			wantErr: true,
		},
		{
			name:    "format outside whitelist rejected",
			policy:  newPolicy("fun-asr-upstream-mapped"),
			frame:   realtimepipe.Frame{Opcode: websocket.TextMessage, Payload: asrRunTaskFrame(t, "client-visible-model", 16000, "flac")},
			wantErr: true,
		},
		{
			name:   "missing format rejected",
			policy: newPolicy("fun-asr-upstream-mapped"),
			frame: realtimepipe.Frame{Opcode: websocket.TextMessage, Payload: func() []byte {
				payload, err := common.Marshal(map[string]any{
					"header":  map[string]any{"action": "run-task", "task_id": "task-gw-1"},
					"payload": map[string]any{"model": "m", "task_parameters": map[string]any{"sample_rate": 16000}},
				})
				require.NoError(t, err)
				return payload
			}()},
			wantErr: true,
		},
		{
			name:   "non-run-task text passes byte-identical",
			policy: newPolicy("fun-asr-upstream-mapped"),
			frame:  realtimepipe.Frame{Opcode: websocket.TextMessage, Payload: asrFinishTaskFrame(t)},
			inspect: func(t *testing.T, out realtimepipe.Frame) {
				assert.Equal(t, asrFinishTaskFrame(t), out.Payload)
			},
		},
		{
			name:   "non-JSON text passes through",
			policy: newPolicy("fun-asr-upstream-mapped"),
			frame:  realtimepipe.Frame{Opcode: websocket.TextMessage, Payload: garbage},
			inspect: func(t *testing.T, out realtimepipe.Frame) {
				assert.Equal(t, garbage, out.Payload)
			},
		},
		{
			name:   "binary frame passes through",
			policy: newPolicy("fun-asr-upstream-mapped"),
			frame:  realtimepipe.Frame{Opcode: websocket.BinaryMessage, Payload: binary},
			inspect: func(t *testing.T, out realtimepipe.Frame) {
				assert.Equal(t, binary, out.Payload)
				assert.Equal(t, websocket.BinaryMessage, out.Opcode)
			},
		},
		{
			name:   "empty upstream model leaves model untouched",
			policy: newPolicy(""),
			frame:  realtimepipe.Frame{Opcode: websocket.TextMessage, Payload: asrRunTaskFrame(t, "client-visible-model", 16000, "wav")},
			inspect: func(t *testing.T, out realtimepipe.Frame) {
				var payload map[string]any
				require.NoError(t, common.Unmarshal(out.Payload, &payload))
				assert.Equal(t, "client-visible-model", payload["payload"].(map[string]any)["model"])
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := tt.policy.OnClientFrame(tt.frame)
			if tt.wantErr {
				require.Error(t, err)
				var paramErr *asrParamError
				require.ErrorAs(t, err, &paramErr)
				assert.Equal(t, tt.frame.Payload, out.Payload)
				return
			}
			require.NoError(t, err)
			if tt.inspect != nil {
				tt.inspect(t, out)
			}
		})
	}
}

// TestAsrErrorContractMapping covers the six-category mapping and the
// synthesized terminal-error frame shape.
func TestAsrErrorContractMapping(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"param violation", &asrParamError{detail: "bad format"}, asrErrInvalidParameter},
		{"idle timeout", realtimepipe.ErrIdleTimeout, asrErrTimeout},
		{"max duration", realtimepipe.ErrMaxDuration, asrErrTimeout},
		{"frame too large", realtimepipe.ErrFrameTooLarge, asrErrRateLimited},
		{"upstream byte limit", realtimepipe.ErrUpstreamByteLimit, asrErrRateLimited},
		{"downstream byte limit", realtimepipe.ErrDownstreamByteLimit, asrErrRateLimited},
		{"wrapped sentinel", fmt.Errorf("read from upstream failed: %w", realtimepipe.ErrIdleTimeout), asrErrTimeout},
		{"unknown transport failure", errors.New("boom"), asrErrUpstreamUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, asrErrorKind(tt.err))
		})
	}

	t.Run("error frame template", func(t *testing.T) {
		frame := buildAsrErrorFrame("task-9", asrErrTimeout, "idle timeout exceeded")
		assert.Equal(t, websocket.TextMessage, frame.Opcode)
		var wire struct {
			Header struct {
				TaskID       string `json:"task_id"`
				Event        string `json:"event"`
				ErrorCode    string `json:"error_code"`
				ErrorMessage string `json:"error_message"`
			} `json:"header"`
			Payload struct {
				Output any `json:"output"`
				Usage  any `json:"usage"`
			} `json:"payload"`
		}
		require.NoError(t, common.Unmarshal(frame.Payload, &wire))
		assert.Equal(t, "task-9", wire.Header.TaskID)
		assert.Equal(t, asrEventTaskFailed, wire.Header.Event)
		assert.Equal(t, asrErrTimeout, wire.Header.ErrorCode)
		assert.Equal(t, "idle timeout exceeded", wire.Header.ErrorMessage)
		assert.Nil(t, wire.Payload.Output)
		assert.Nil(t, wire.Payload.Usage)
	})
}

// ---------------------------------------------------------------------------
// Integration matrix: fake upstream + direct DoResponse drive.
// ---------------------------------------------------------------------------

// TestIntegrationFullNormalFlow drives the whole happy path: run-task with
// model overwrite, byte-identical binary audio both ways, cumulative usage
// replaced by the terminal usage, and the client ending the session (the
// gateway must not tear down on its own after the terminal event).
func TestIntegrationFullNormalFlow(t *testing.T) {
	var (
		started  = asrServerFrame(t, "task-started", nil)
		result1  = asrServerFrame(t, "result-generated", map[string]any{"duration": 1.5})
		result2  = asrServerFrame(t, "result-generated", map[string]any{"duration": 3.25})
		finished = asrServerFrame(t, "task-finished", map[string]any{"input_tokens": 120, "output_tokens": 30})
		beat     = asrHeartbeatFrame(t, nil)
		audio1   = []byte{0x01, 0x02, 0x03, 0x04, 0xDE, 0xAD}
		audio2   = bytes.Repeat([]byte{0x7F}, 2048)
		runTask  = asrRunTaskFrame(t, "fun-asr-realtime", 16000, "pcm")
		finish   = asrFinishTaskFrame(t)
	)

	script := func(conn *websocket.Conn, received *frameRecorder) error {
		for {
			op, data, err := conn.ReadMessage()
			if err != nil {
				return err
			}
			received.add(op, data)
			switch len(received.all()) {
			case 1: // run-task received
				_ = conn.WriteMessage(websocket.TextMessage, started)
			case 2: // first audio chunk received
				_ = conn.WriteMessage(websocket.TextMessage, result1)
				_ = conn.WriteMessage(websocket.TextMessage, beat)
			case 3: // second audio chunk received
				_ = conn.WriteMessage(websocket.TextMessage, result2)
			case 4: // finish-task received
				_ = conn.WriteMessage(websocket.TextMessage, finished)
			}
		}
	}
	fu := newFakeUpstream(t, script)
	pair := newFakeClientPair(t)

	target, _, err := websocket.DefaultDialer.Dial(fu.wsURL, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = target.Close() })

	done := runDoResponse(t, newAsrRelayInfo(pair.gwConn, target))

	// The client speaks the upstream protocol straight through the gateway.
	require.NoError(t, pair.client.WriteMessage(websocket.TextMessage, runTask))
	require.Equal(t, started, readFrame(t, pair.client).Payload)

	require.NoError(t, pair.client.WriteMessage(websocket.BinaryMessage, audio1))
	require.Equal(t, result1, readFrame(t, pair.client).Payload)
	require.Equal(t, beat, readFrame(t, pair.client).Payload)

	require.NoError(t, pair.client.WriteMessage(websocket.BinaryMessage, audio2))
	require.Equal(t, result2, readFrame(t, pair.client).Payload)

	require.NoError(t, pair.client.WriteMessage(websocket.TextMessage, finish))
	require.Equal(t, finished, readFrame(t, pair.client).Payload)

	// The gateway did not close after the terminal event; the client ends
	// the session.
	deadline := time.Now().Add(time.Second)
	require.NoError(t, pair.client.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), deadline))

	res := waitDoResponse(t, done)
	require.Nil(t, res.err)
	usage, ok := res.usage.(*dto.AsrUsage)
	require.True(t, ok)
	assert.Equal(t, 3.25, usage.DurationSeconds)
	assert.Equal(t, 120, usage.InputTokens)
	assert.Equal(t, 30, usage.OutputTokens)
	assert.Equal(t, dto.AsrUsageSourceFinal, usage.Source)

	// The gateway-measured facts ride the usage payload (06-04 wiring): the
	// forwarded byte count covers run-task, both audio chunks and finish-task;
	// the run-task declarations are captured for the fallback tiers.
	assert.Equal(t, int64(len(runTask)+len(audio1)+len(audio2)+len(finish)), usage.ForwardedBytes)
	assert.Equal(t, 16000, usage.DeclaredSampleRate)
	assert.Equal(t, "pcm", usage.DeclaredFormat)

	// Upstream saw the rewritten run-task and byte-identical binary and
	// passthrough frames.
	received := fu.received.all()
	require.Len(t, received, 4)
	require.Equal(t, websocket.TextMessage, received[0].Opcode)
	var runTaskWire map[string]any
	require.NoError(t, common.Unmarshal(received[0].Payload, &runTaskWire))
	runTaskPayload := runTaskWire["payload"].(map[string]any)
	assert.Equal(t, "fun-asr-upstream-mapped", runTaskPayload["model"])
	assert.Equal(t, "task-gw-1", runTaskWire["header"].(map[string]any)["task_id"])
	params := runTaskPayload["task_parameters"].(map[string]any)
	assert.Equal(t, float64(16000), params["sample_rate"])
	assert.Equal(t, "pcm", params["format"])
	assert.Equal(t, "audio", runTaskPayload["task_group"])
	require.Equal(t, websocket.BinaryMessage, received[1].Opcode)
	assert.Equal(t, audio1, received[1].Payload)
	require.Equal(t, websocket.BinaryMessage, received[2].Opcode)
	assert.Equal(t, audio2, received[2].Payload)
	require.Equal(t, websocket.TextMessage, received[3].Opcode)
	assert.Equal(t, finish, received[3].Payload)

	waitForScriptEnd(t, fu)
}

// TestIntegrationClientDisconnect covers the client vanishing mid-session:
// the pipe winds down, closes the upstream, and the tracked usage survives.
func TestIntegrationClientDisconnect(t *testing.T) {
	var (
		started = asrServerFrame(t, "task-started", nil)
		result  = asrServerFrame(t, "result-generated", map[string]any{"duration": 2.0})
		runTask = asrRunTaskFrame(t, "fun-asr-realtime", 16000, "pcm")
	)
	script := func(conn *websocket.Conn, received *frameRecorder) error {
		op, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		received.add(op, data)
		_ = conn.WriteMessage(websocket.TextMessage, started)
		_ = conn.WriteMessage(websocket.TextMessage, result)
		return drainFrames(conn, received)
	}
	fu := newFakeUpstream(t, script)
	pair := newFakeClientPair(t)

	target, _, err := websocket.DefaultDialer.Dial(fu.wsURL, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = target.Close() })

	done := runDoResponse(t, newAsrRelayInfo(pair.gwConn, target))

	require.NoError(t, pair.client.WriteMessage(websocket.TextMessage, runTask))
	require.Equal(t, started, readFrame(t, pair.client).Payload)
	require.Equal(t, result, readFrame(t, pair.client).Payload)

	// Abrupt disconnect, no close frame.
	require.NoError(t, pair.client.Close())

	res := waitDoResponse(t, done)
	require.Nil(t, res.err)
	usage, ok := res.usage.(*dto.AsrUsage)
	require.True(t, ok)
	assert.Equal(t, 2.0, usage.DurationSeconds)
	assert.Equal(t, dto.AsrUsageSourceStream, usage.Source)
	// Only the run-task frame was forwarded before the disconnect.
	assert.Equal(t, int64(len(runTask)), usage.ForwardedBytes)
	assert.Equal(t, 16000, usage.DeclaredSampleRate)
	assert.Equal(t, "pcm", usage.DeclaredFormat)

	waitForScriptEnd(t, fu)
}

// TestIntegrationUpstreamTaskFailed covers the upstream terminal failure:
// the error frame passes through byte-identical and the gateway adds no
// synthesized frame of its own.
func TestIntegrationUpstreamTaskFailed(t *testing.T) {
	var (
		started = asrServerFrame(t, "task-started", nil)
		failed  = asrFailedFrame(t)
		runTask = asrRunTaskFrame(t, "fun-asr-realtime", 16000, "pcm")
	)
	script := func(conn *websocket.Conn, received *frameRecorder) error {
		op, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		received.add(op, data)
		_ = conn.WriteMessage(websocket.TextMessage, started)
		_ = conn.WriteMessage(websocket.TextMessage, failed)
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

	done := runDoResponse(t, newAsrRelayInfo(pair.gwConn, target))

	require.NoError(t, pair.client.WriteMessage(websocket.TextMessage, runTask))
	require.Equal(t, started, readFrame(t, pair.client).Payload)
	require.Equal(t, failed, readFrame(t, pair.client).Payload)

	// Exactly the two upstream frames reached the client, then the close.
	_, err = tryReadFrame(pair.client)
	var closeErr *websocket.CloseError
	require.ErrorAs(t, err, &closeErr)

	res := waitDoResponse(t, done)
	require.Nil(t, res.err)
	usage, ok := res.usage.(*dto.AsrUsage)
	require.True(t, ok)
	assert.Empty(t, usage.Source)

	received := fu.received.all()
	require.Len(t, received, 1)
	var runTaskWire map[string]any
	require.NoError(t, common.Unmarshal(received[0].Payload, &runTaskWire))
	assert.Equal(t, "fun-asr-upstream-mapped", runTaskWire["payload"].(map[string]any)["model"])
	waitForScriptEnd(t, fu)
}

// TestIntegrationGuards covers the idle-timeout and max-duration guards:
// both synthesize the terminal error frame with the timeout category and
// wind the session down.
func TestIntegrationGuards(t *testing.T) {
	t.Run("idle timeout", func(t *testing.T) {
		swapAsrGuards(t, realtimepipe.Guards{IdleTimeout: 300 * time.Millisecond, MaxConnDuration: 10 * time.Second})
		var (
			started = asrServerFrame(t, "task-started", nil)
			runTask = asrRunTaskFrame(t, "fun-asr-realtime", 16000, "pcm")
		)
		script := func(conn *websocket.Conn, received *frameRecorder) error {
			op, data, err := conn.ReadMessage()
			if err != nil {
				return err
			}
			received.add(op, data)
			_ = conn.WriteMessage(websocket.TextMessage, started)
			return drainFrames(conn, received)
		}
		fu := newFakeUpstream(t, script)
		pair := newFakeClientPair(t)

		target, _, err := websocket.DefaultDialer.Dial(fu.wsURL, nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = target.Close() })

		done := runDoResponse(t, newAsrRelayInfo(pair.gwConn, target))

		require.NoError(t, pair.client.WriteMessage(websocket.TextMessage, runTask))
		require.Equal(t, started, readFrame(t, pair.client).Payload)

		// Silence from both sides trips the idle guard with a synthesized
		// terminal error frame.
		rec, err := tryReadFrame(pair.client)
		require.NoError(t, err)
		var wire struct {
			Header struct {
				Event        string `json:"event"`
				ErrorCode    string `json:"error_code"`
				ErrorMessage string `json:"error_message"`
				TaskID       string `json:"task_id"`
			} `json:"header"`
		}
		require.NoError(t, common.Unmarshal(rec.Payload, &wire))
		assert.Equal(t, asrEventTaskFailed, wire.Header.Event)
		assert.Equal(t, asrErrTimeout, wire.Header.ErrorCode)
		assert.Contains(t, wire.Header.ErrorMessage, "idle timeout")
		assert.Equal(t, "task-gw-1", wire.Header.TaskID)

		_, err = tryReadFrame(pair.client)
		var closeErr *websocket.CloseError
		require.ErrorAs(t, err, &closeErr)

		res := waitDoResponse(t, done)
		require.Error(t, res.err)
		require.ErrorIs(t, res.err.Err, realtimepipe.ErrIdleTimeout)
		waitForScriptEnd(t, fu)
	})

	t.Run("max duration", func(t *testing.T) {
		swapAsrGuards(t, realtimepipe.Guards{IdleTimeout: 10 * time.Second, MaxConnDuration: 400 * time.Millisecond})
		var (
			started = asrServerFrame(t, "task-started", nil)
			runTask = asrRunTaskFrame(t, "fun-asr-realtime", 16000, "pcm")
		)
		script := func(conn *websocket.Conn, received *frameRecorder) error {
			op, data, err := conn.ReadMessage()
			if err != nil {
				return err
			}
			received.add(op, data)
			_ = conn.WriteMessage(websocket.TextMessage, started)
			return drainFrames(conn, received)
		}
		fu := newFakeUpstream(t, script)
		pair := newFakeClientPair(t)

		target, _, err := websocket.DefaultDialer.Dial(fu.wsURL, nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = target.Close() })

		done := runDoResponse(t, newAsrRelayInfo(pair.gwConn, target))

		require.NoError(t, pair.client.WriteMessage(websocket.TextMessage, runTask))
		require.Equal(t, started, readFrame(t, pair.client).Payload)

		rec, err := tryReadFrame(pair.client)
		require.NoError(t, err)
		var wire struct {
			Header struct {
				Event        string `json:"event"`
				ErrorCode    string `json:"error_code"`
				ErrorMessage string `json:"error_message"`
			} `json:"header"`
		}
		require.NoError(t, common.Unmarshal(rec.Payload, &wire))
		assert.Equal(t, asrEventTaskFailed, wire.Header.Event)
		assert.Equal(t, asrErrTimeout, wire.Header.ErrorCode)
		assert.Contains(t, wire.Header.ErrorMessage, "max connection duration")

		res := waitDoResponse(t, done)
		require.Error(t, res.err)
		require.ErrorIs(t, res.err.Err, realtimepipe.ErrMaxDuration)
		waitForScriptEnd(t, fu)
	})
}

// TestIntegrationAdminForceClose covers the operator kill switch: the same
// wsmanager hook production registers closes both sockets and the pipe winds
// down instead of hanging.
func TestIntegrationAdminForceClose(t *testing.T) {
	var (
		started = asrServerFrame(t, "task-started", nil)
		runTask = asrRunTaskFrame(t, "fun-asr-realtime", 16000, "pcm")
	)
	script := func(conn *websocket.Conn, received *frameRecorder) error {
		op, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		received.add(op, data)
		_ = conn.WriteMessage(websocket.TextMessage, started)
		return drainFrames(conn, received)
	}
	fu := newFakeUpstream(t, script)
	pair := newFakeClientPair(t)

	target, _, err := websocket.DefaultDialer.Dial(fu.wsURL, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = target.Close() })

	info := newAsrRelayInfo(pair.gwConn, target)
	done := runDoResponse(t, info)

	require.NoError(t, pair.client.WriteMessage(websocket.TextMessage, runTask))
	require.Equal(t, started, readFrame(t, pair.client).Payload)

	// Production wiring from relay.WssHelper: the admin close writes close
	// controls and closes both raw sockets.
	const channelID = 602001
	unregister := wsmanager.Register(channelID, wsmanager.KindRealtime, func(reason string) {
		deadline := time.Now().Add(time.Second)
		closeMessage := websocket.FormatCloseMessage(websocket.ClosePolicyViolation, reason)
		_ = info.ClientWs.WriteControl(websocket.CloseMessage, closeMessage, deadline)
		_ = info.TargetWs.WriteControl(websocket.CloseMessage, closeMessage, deadline)
		_ = info.ClientWs.Close()
		_ = info.TargetWs.Close()
	})
	t.Cleanup(unregister)

	require.Positive(t, wsmanager.CloseChannel(channelID, "unit test force close"))

	waitDoResponse(t, done)
	waitForScriptEnd(t, fu)

	_, err = tryReadFrame(pair.client)
	var closeErr *websocket.CloseError
	require.ErrorAs(t, err, &closeErr)
}
