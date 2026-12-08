package ali_bailian_asr

import (
	"encoding/binary"
	"fmt"
	"math"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Real-upstream E2E harness for the manual items H2/H3/H4/H5 of plan 06. The
// driving style is identical to the fake integration matrix above (adaptor
// DoResponse with both websocket ends in RelayInfo); only the upstream
// changes from the scripted fake to the real DashScope endpoint.
//
// Everything is operator-gated by environment variables and skips cleanly
// without them, so CI never touches the real upstream:
//
//	ASR_E2E_KEY         real DashScope API key (bare, not the channel JSON
//	                    form; the harness wraps it with the workspace below).
//	                    Never written to disk, never logged: only the first
//	                    six characters appear, masked.
//	ASR_E2E_WORKSPACE   workspace id the key belongs to (routes the URL).
//	ASR_E2E_REGION      optional region host segment (ChannelBaseUrl form),
//	                    default cn-beijing.maas.aliyuncs.com/api-ws/v1/inference.
//	ASR_E2E_AUDIO       optional path to a 16 kHz mono wav; default is a
//	                    generated 2-second sine wav (hand-written header).
//	ASR_E2E_MODEL       optional upstream model, default fun-asr-realtime.
//	ASR_E2E_CONCURRENCY opt-in concurrency ramp (>1 runs the 5/10/20 tiers).

// realProbeChunkSize is one audio frame: 3200 B = 100 ms of 16 kHz mono
// 16-bit PCM.
const realProbeChunkSize = 3200

// Every probe step is bounded; a timeout is recorded as an outcome shape,
// never a hang.
const (
	realProbeWriteTimeout     = 10 * time.Second
	realProbeHandshakeTimeout = 15 * time.Second
	realProbeStartedTimeout   = 15 * time.Second
	realProbeFinishedTimeout  = 45 * time.Second
	realProbeReaderDrain      = 10 * time.Second
	realProbeSettleTimeout    = 15 * time.Second
)

// realUpstreamEnvOrSkip reads the mandatory env gates; without the key both
// real-upstream tests skip (the operator-gated contract of this harness).
func realUpstreamEnvOrSkip(t *testing.T) (apiKey, workspace, region string) {
	t.Helper()
	apiKey = strings.TrimSpace(os.Getenv("ASR_E2E_KEY"))
	if apiKey == "" {
		t.Skip("ASR_E2E_KEY not set; real-upstream items are operator-gated")
	}
	workspace = strings.TrimSpace(os.Getenv("ASR_E2E_WORKSPACE"))
	if workspace == "" {
		t.Fatal("ASR_E2E_WORKSPACE not set; the bailian key routes by workspace")
	}
	region = strings.TrimSpace(os.Getenv("ASR_E2E_REGION"))
	if region == "" {
		region = defaultRegionHost
	}
	return apiKey, workspace, region
}

// realUpstreamModel picks the probe model; H2 targets fun-asr-realtime.
func realUpstreamModel() string {
	if model := strings.TrimSpace(os.Getenv("ASR_E2E_MODEL")); model != "" {
		return model
	}
	return "fun-asr-realtime"
}

// realUpstreamConcurrency parses the ramp opt-in; values <= 1 keep it off.
func realUpstreamConcurrency() int {
	if raw := strings.TrimSpace(os.Getenv("ASR_E2E_CONCURRENCY")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			return n
		}
	}
	return 1
}

// realUpstreamKeyJSON wraps the bare key into the channel key line shape the
// adaptor parses (bailianKey).
func realUpstreamKeyJSON(t *testing.T, apiKey, workspace string) string {
	t.Helper()
	payload, err := common.Marshal(bailianKey{APIKey: apiKey, WorkspaceID: workspace})
	require.NoError(t, err)
	return string(payload)
}

// maskRealKey renders the log-safe form of the probe key: six leading
// characters at most, never the whole secret.
func maskRealKey(key string) string {
	if len(key) <= 6 {
		return fmt.Sprintf("<masked len=%d>", len(key))
	}
	return key[:6] + "***"
}

// realUpstreamSineWav synthesizes a 2-second 16 kHz mono 16-bit PCM sine wav
// with a hand-written 44-byte RIFF header (no third-party dependency).
func realUpstreamSineWav(t *testing.T) []byte {
	t.Helper()
	const (
		sampleRate = 16000
		seconds    = 2
		frequency  = 440.0
		amplitude  = 8000
	)
	samples := sampleRate * seconds
	dataSize := samples * 2
	wav := make([]byte, 44+dataSize)
	copy(wav[0:], "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(36+dataSize))
	copy(wav[8:], "WAVE")
	copy(wav[12:], "fmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	binary.LittleEndian.PutUint16(wav[20:], 1)            // PCM
	binary.LittleEndian.PutUint16(wav[22:], 1)            // mono
	binary.LittleEndian.PutUint32(wav[24:], sampleRate)   // sample rate
	binary.LittleEndian.PutUint32(wav[28:], sampleRate*2) // byte rate
	binary.LittleEndian.PutUint16(wav[32:], 2)            // block align
	binary.LittleEndian.PutUint16(wav[34:], 16)           // bits per sample
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], uint32(dataSize))
	for i := range samples {
		v := int16(math.Sin(2*math.Pi*frequency*float64(i)/sampleRate) * amplitude)
		binary.LittleEndian.PutUint16(wav[44+i*2:], uint16(v))
	}
	return wav
}

// loadRealUpstreamAudio resolves the probe audio: the operator-provided wav
// or the generated sine wav.
func loadRealUpstreamAudio(t *testing.T) []byte {
	t.Helper()
	if path := strings.TrimSpace(os.Getenv("ASR_E2E_AUDIO")); path != "" {
		data, err := os.ReadFile(path)
		require.NoError(t, err, "ASR_E2E_AUDIO must point to a readable 16 kHz mono wav")
		t.Logf("probe audio: ASR_E2E_AUDIO %s (%d bytes)", path, len(data))
		return data
	}
	wav := realUpstreamSineWav(t)
	t.Logf("probe audio: generated 2s 16kHz mono sine wav (%d bytes)", len(wav))
	return wav
}

// realUsageSample is one captured usage-bearing (non-heartbeat) frame, in
// arrival order. Field presence is tracked separately because the two model
// families bill different fields.
type realUsageSample struct {
	event        string
	duration     float64
	inputTokens  int64
	outputTokens int64
	hasDuration  bool
	hasTokens    bool
}

// realUpstreamOutcome records one probe session without testify: it is
// filled from reader/send goroutines, so the assertions stay in the test
// goroutine.
type realUpstreamOutcome struct {
	dialStatus    string
	sendErr       string
	readClosedBy  string
	started       bool
	finished      bool
	failCode      string
	failMessage   string
	usageSamples  []realUsageSample
	startedAfter  time.Duration
	finishedAfter time.Duration
	final         *dto.AsrUsage
	doRespErr     string
}

// shape is the probe's failure taxonomy; the ramp histogram prints these
// forms verbatim so the operator reads the upstream rejection shape (H1/H5).
func (o *realUpstreamOutcome) shape() string {
	switch {
	case o.dialStatus != "":
		return "dial " + o.dialStatus
	case o.sendErr != "":
		return "client send error"
	case o.failCode != "":
		return "task-failed " + o.failCode
	case !o.started:
		return "no task-started"
	case !o.finished:
		return "no task-finished"
	case o.doRespErr != "":
		return "settlement error"
	default:
		return "ok"
	}
}

// runRealUpstreamSession drives one full session against the real upstream:
// run-task → task-started → streamed wav → finish-task → task-finished, then
// the client closes (D-09: the gateway never closes on its own). Testify-free
// by design so the ramp can call it from goroutines.
func runRealUpstreamSession(t *testing.T, pair *fakeClientPair, runTask, finish []byte,
	keyJSON, region, model string, audio []byte, pace time.Duration) realUpstreamOutcome {
	out := realUpstreamOutcome{}
	var mu sync.Mutex

	info := &relaycommon.RelayInfo{
		ClientWs: pair.gwConn,
		ChannelMeta: &relaycommon.ChannelMeta{
			ApiKey:            keyJSON,
			ChannelBaseUrl:    region,
			UpstreamModelName: model,
		},
	}
	// The URL and header come from the production adaptor methods, so the
	// probe exercises the real wss://<workspace>.<region> and Authorization
	// construction.
	adaptor := &Adaptor{}
	url, err := adaptor.GetRequestURL(info)
	if err != nil {
		out.dialStatus = "request url: " + err.Error()
		return out
	}
	hdr := http.Header{}
	if err := adaptor.SetupRequestHeader(nil, &hdr, info); err != nil {
		out.dialStatus = "request header: " + err.Error()
		return out
	}
	dialer := websocket.Dialer{HandshakeTimeout: realProbeHandshakeTimeout}
	target, resp, err := dialer.Dial(url, hdr)
	if err != nil {
		if resp != nil {
			out.dialStatus = fmt.Sprintf("handshake rejected (HTTP %d)", resp.StatusCode)
			_ = resp.Body.Close()
		} else {
			out.dialStatus = err.Error()
		}
		return out
	}
	defer target.Close()
	info.TargetWs = target

	done := runDoResponse(t, info)
	startedCh := make(chan struct{}, 1)
	terminalCh := make(chan string, 1)
	readerDone := make(chan struct{})
	sentAt := time.Now()

	// The reader mirrors the production tap's口径: text frames only, heartbeat
	// frames excluded from usage sampling, usage tolerated on any event with
	// the terminal event overriding nothing here (ordering is preserved for
	// the H2 monotonicity check).
	go func() {
		defer close(readerDone)
		for {
			op, data, err := pair.client.ReadMessage()
			if err != nil {
				mu.Lock()
				out.readClosedBy = err.Error()
				mu.Unlock()
				return
			}
			if op != websocket.TextMessage {
				continue
			}
			var wire struct {
				Header struct {
					Event        string `json:"event"`
					ErrorCode    string `json:"error_code"`
					ErrorMessage string `json:"error_message"`
				} `json:"header"`
				Payload struct {
					Output struct {
						Sentence struct {
							Heartbeat bool `json:"heartbeat"`
						} `json:"sentence"`
					} `json:"output"`
					Usage common.RawMessage `json:"usage"`
				} `json:"payload"`
			}
			if err := common.Unmarshal(data, &wire); err != nil {
				continue
			}
			if !wire.Payload.Output.Sentence.Heartbeat &&
				len(wire.Payload.Usage) > 0 && string(wire.Payload.Usage) != "null" {
				var parsed struct {
					Duration        *float64 `json:"duration"`
					DurationSeconds *float64 `json:"duration_seconds"`
					InputTokens     *int64   `json:"input_tokens"`
					OutputTokens    *int64   `json:"output_tokens"`
				}
				if err := common.Unmarshal(wire.Payload.Usage, &parsed); err == nil {
					sample := realUsageSample{event: wire.Header.Event}
					if parsed.DurationSeconds != nil {
						sample.duration, sample.hasDuration = *parsed.DurationSeconds, true
					} else if parsed.Duration != nil {
						sample.duration, sample.hasDuration = *parsed.Duration, true
					}
					if parsed.InputTokens != nil {
						sample.inputTokens, sample.hasTokens = *parsed.InputTokens, true
					}
					if parsed.OutputTokens != nil {
						sample.outputTokens = *parsed.OutputTokens
					}
					mu.Lock()
					out.usageSamples = append(out.usageSamples, sample)
					mu.Unlock()
				}
			}
			mu.Lock()
			switch wire.Header.Event {
			case asrEventTaskStarted:
				if !out.started {
					out.started = true
					out.startedAfter = time.Since(sentAt)
				}
			case asrEventTaskFinished:
				out.finished = true
			case asrEventTaskFailed:
				out.failCode = wire.Header.ErrorCode
				out.failMessage = wire.Header.ErrorMessage
			}
			mu.Unlock()
			switch wire.Header.Event {
			case asrEventTaskStarted:
				select {
				case startedCh <- struct{}{}:
				default:
				}
			case asrEventTaskFinished:
				select {
				case terminalCh <- "finished":
				default:
				}
			case asrEventTaskFailed:
				select {
				case terminalCh <- "failed":
				default:
				}
			}
		}
	}()

	write := func(op int, data []byte) bool {
		_ = pair.client.SetWriteDeadline(time.Now().Add(realProbeWriteTimeout))
		if err := pair.client.WriteMessage(op, data); err != nil {
			out.sendErr = err.Error()
			return false
		}
		return true
	}

	aborted := !write(websocket.TextMessage, runTask)
	if !aborted {
		select {
		case <-startedCh:
		case <-terminalCh:
			aborted = true
		case <-time.After(realProbeStartedTimeout):
			aborted = true
		}
	}
	// Stream the wav while the session is alive; the ramp uses accelerated
	// pacing, the single session runs at 1× realtime.
	if !aborted {
		for off := 0; off < len(audio) && !aborted; off += realProbeChunkSize {
			end := min(off+realProbeChunkSize, len(audio))
			if !write(websocket.BinaryMessage, audio[off:end]) {
				break
			}
			if end == len(audio) {
				break
			}
			select {
			case <-time.After(pace):
			case <-terminalCh:
				aborted = true
			}
		}
	}
	if !aborted && write(websocket.TextMessage, finish) {
		select {
		case <-terminalCh:
			mu.Lock()
			out.finishedAfter = time.Since(sentAt)
			mu.Unlock()
		case <-time.After(realProbeFinishedTimeout):
		}
	}

	// The client ends the session after the terminal event.
	deadline := time.Now().Add(5 * time.Second)
	_ = pair.client.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.CloseNormalClosure, "probe complete"), deadline)
	_ = pair.client.Close()

	select {
	case <-readerDone:
	case <-time.After(realProbeReaderDrain):
	}
	select {
	case res := <-done:
		if res.err != nil {
			out.doRespErr = res.err.Error()
		}
		if usage, ok := res.usage.(*dto.AsrUsage); ok {
			out.final = usage
		}
	case <-time.After(realProbeSettleTimeout):
		out.doRespErr = "DoResponse did not return in time"
	}
	return out
}

// TestRealUpstreamASRSession covers H2/H3 against the real upstream: the full
// event sequence (run-task → task-started → audio → finish-task →
// task-finished) must complete, and every captured usage frame must be
// non-decreasing — the D-05 cumulative semantics, first verified here.
// The settlement usage line doubles as the H4 reconciliation input.
func TestRealUpstreamASRSession(t *testing.T) {
	apiKey, workspace, region := realUpstreamEnvOrSkip(t)
	model := realUpstreamModel()
	keyJSON := realUpstreamKeyJSON(t, apiKey, workspace)
	audio := loadRealUpstreamAudio(t)

	t.Logf("real upstream probe: model=%s workspace=%s region=%s key=%s audio=%d bytes",
		model, workspace, region, maskRealKey(apiKey), len(audio))

	runTask := asrRunTaskFrame(t, model, 16000, "wav")
	finish := asrFinishTaskFrame(t)
	pair := newFakeClientPair(t)
	// 1× realtime pacing: 100 ms per 100 ms chunk.
	out := runRealUpstreamSession(t, pair, runTask, finish, keyJSON, region, model, audio, 100*time.Millisecond)
	t.Logf("session dump: started=%v startedAfter=%s finished=%v finishedAfter=%s failCode=%q failMessage=%q dialStatus=%q sendErr=%v doRespErr=%v final=%+v",
		out.started, out.startedAfter, out.finished, out.finishedAfter, out.failCode, out.failMessage, out.dialStatus, out.sendErr, out.doRespErr, out.final)

	require.Empty(t, out.dialStatus, "upstream dial failed")
	require.Empty(t, out.sendErr, "client-side send failure")
	require.True(t, out.started, "task-started never arrived")
	require.True(t, out.finished, "task-finished never arrived")
	require.Empty(t, out.failCode, "upstream rejected the session: %s %s", out.failCode, out.failMessage)
	require.Empty(t, out.doRespErr)
	require.NotNil(t, out.final, "settlement usage missing")
	require.NotEmpty(t, out.final.Source)
	t.Logf("session timing: task-started after %s, task-finished after %s, usage source=%s",
		out.startedAfter, out.finishedAfter, out.final.Source)
	t.Logf("settlement usage: duration=%.3fs input_tokens=%d output_tokens=%d forwarded_bytes=%d declared=%dHz/%s",
		out.final.DurationSeconds, out.final.InputTokens, out.final.OutputTokens,
		out.final.ForwardedBytes, out.final.DeclaredSampleRate, out.final.DeclaredFormat)

	// H2 口径检查: list the captured usage frames, then assert the cumulative
	// (non-decreasing) semantics when at least two frames arrived.
	for i, s := range out.usageSamples {
		if i == 30 {
			t.Logf("usage[%d...] (+%d more frames not listed)", i, len(out.usageSamples)-i)
			break
		}
		t.Logf("usage[%d] event=%s duration=%.3f input_tokens=%d output_tokens=%d",
			i, s.event, s.duration, s.inputTokens, s.outputTokens)
	}
	if len(out.usageSamples) >= 2 {
		for i := 1; i < len(out.usageSamples); i++ {
			prev, cur := out.usageSamples[i-1], out.usageSamples[i]
			if prev.hasDuration && cur.hasDuration {
				assert.LessOrEqual(t, prev.duration, cur.duration,
					"usage duration decreased at sample %d: upstream ships incremental usage, not cumulative", i)
			}
			if prev.hasTokens && cur.hasTokens {
				assert.LessOrEqual(t, prev.inputTokens, cur.inputTokens,
					"input_tokens decreased at sample %d: upstream ships incremental usage, not cumulative", i)
				assert.LessOrEqual(t, prev.outputTokens, cur.outputTokens,
					"output_tokens decreased at sample %d: upstream ships incremental usage, not cumulative", i)
			}
		}
		first, last := out.usageSamples[0], out.usageSamples[len(out.usageSamples)-1]
		if first.hasDuration && last.hasDuration {
			t.Logf("H2 evidence: %d usage frames, duration first=%.3f last=%.3f delta=%.3f (non-decreasing asserted above)",
				len(out.usageSamples), first.duration, last.duration, last.duration-first.duration)
		} else {
			t.Logf("H2 evidence: %d usage frames captured; duration field absent on first/last", len(out.usageSamples))
		}
	} else {
		t.Logf("H2 evidence inconclusive: %d usage-bearing (non-heartbeat) frames captured", len(out.usageSamples))
	}

	// The gateway-measured facts ride the usage payload, same contract the
	// fake integration test pins: the probe wrote exactly run-task + audio +
	// finish-task, all whitelisted (16 kHz / wav).
	assert.Equal(t, 16000, out.final.DeclaredSampleRate)
	assert.Equal(t, "wav", out.final.DeclaredFormat)
	assert.Equal(t, int64(len(runTask)+len(audio)+len(finish)), out.final.ForwardedBytes)
}

// TestRealUpstreamASRConcurrencyRamp covers H5 and gives H1 its empirical
// evidence: tiered concurrent waves (5/10/20, tiers at or below the opt-in
// value) over the same wav, each wave reporting success/failure and the
// upstream rejection shapes. The highest fully-green tier is the measured
// workspace concurrency floor.
func TestRealUpstreamASRConcurrencyRamp(t *testing.T) {
	apiKey, workspace, region := realUpstreamEnvOrSkip(t)
	conc := realUpstreamConcurrency()
	if conc <= 1 {
		t.Skip("ASR_E2E_CONCURRENCY not set above 1; concurrency ramp is opt-in")
	}
	model := realUpstreamModel()
	keyJSON := realUpstreamKeyJSON(t, apiKey, workspace)
	audio := loadRealUpstreamAudio(t)
	t.Logf("concurrency ramp: model=%s workspace=%s region=%s key=%s tiers<=?%d pacing=5x realtime",
		model, workspace, region, maskRealKey(apiKey), conc)

	const rampPacing = 20 * time.Millisecond // 100 ms chunks every 20 ms: 5× realtime
	for _, tier := range []int{5, 10, 20} {
		if tier > conc {
			t.Logf("tier %d skipped: above ASR_E2E_CONCURRENCY=%d", tier, conc)
			continue
		}
		t.Run(fmt.Sprintf("tier-%d", tier), func(t *testing.T) {
			runTask := asrRunTaskFrame(t, model, 16000, "wav")
			finish := asrFinishTaskFrame(t)
			// Pairs are created in the test goroutine (their fixtures use
			// require); the sessions themselves run testify-free.
			pairs := make([]*fakeClientPair, tier)
			for i := range tier {
				pairs[i] = newFakeClientPair(t)
			}
			outcomes := make([]realUpstreamOutcome, tier)

			var wg sync.WaitGroup
			waveStart := time.Now()
			for i := range tier {
				wg.Go(func() {
					outcomes[i] = runRealUpstreamSession(t, pairs[i], runTask, finish,
						keyJSON, region, model, audio, rampPacing)
				})
			}
			wg.Wait()
			wall := time.Since(waveStart)

			shapes := map[string]int{}
			okCount := 0
			for i := range outcomes {
				shape := outcomes[i].shape()
				shapes[shape]++
				if shape == "ok" {
					okCount++
				}
			}
			t.Logf("tier %d | sessions %d | ok %d | failed %d | wave wall %s", tier, tier, okCount, tier-okCount, wall)
			keys := make([]string, 0, len(shapes))
			for k := range shapes {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				if k != "ok" {
					t.Logf("  tier %d rejection: %s x %d", tier, k, shapes[k])
				}
			}
		})
	}
}
