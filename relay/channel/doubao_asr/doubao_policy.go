package doubao_asr

import (
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/realtimepipe"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/gorilla/websocket"
)

// Upstream event names of the Doubao realtime ASR v2 protocol. Client frames
// are JSON events (session.create, input_audio_buffer.append with base64 PCM
// audio); server events carry transcription results and cumulative usage.
const (
	doubaoEventSessionCreated         = "session.created"
	doubaoEventSessionClosed          = "session.closed"
	doubaoEventTranscriptionPartial   = "conversation.item.input_audio_transcription.partial"
	doubaoEventTranscriptionCompleted = "conversation.item.input_audio_transcription.completed"
	doubaoEventError                  = "error"
	doubaoEventSessionFailed          = "session.failed"
)

// Gateway-side error categories (D-10): the six fixed codes synthesized into
// error frames and mapped from upstream error types. Same taxonomy as the
// ali bailian family, kept local so this package stays dependency-free.
const (
	doubaoErrInvalidAuthorization = "invalid_authorization"
	doubaoErrRateLimited          = "rate_limited"
	doubaoErrInsufficientQuota    = "insufficient_quota"
	doubaoErrUpstreamUnavailable  = "upstream_unavailable"
	doubaoErrTimeout              = "timeout"
	doubaoErrInvalidParameter     = "invalid_parameter"
)

// doubaoFramePolicy implements realtimepipe.FramePolicy with zero-validation
// passthrough: every client frame — session.create, input_audio_buffer.append,
// and anything else — is forwarded byte-identical. Doubao's server validates
// its own protocol (the 2026-12-09 real-session probe showed no client-side
// parameter rejection surface), so the gateway keeps no whitelist.
type doubaoFramePolicy struct{}

func (p *doubaoFramePolicy) OnClientFrame(frame realtimepipe.Frame) (realtimepipe.Frame, error) {
	return frame, nil
}

// doubaoUsageTap implements realtimepipe.UsageTap. It parses server text
// events and tracks the latest cumulative usage.audio_duration_ms (a
// non-decreasing millisecond total; the latest observation wins, never a
// sum — D-05 semantics), the latest completed transcript, and forwards
// upstream error events through the pipe's gateway-error seam with the
// six-category mapping. Observation only: frames pass through untouched.
type doubaoUsageTap struct {
	mu   sync.Mutex
	pipe *realtimepipe.Pipe

	usage dto.AsrUsage
	seen  bool
	// transcript is the latest completed transcription text.
	transcript string
}

// setPipe attaches the pipe the tap emits gateway errors through. It must be
// called before pipe.Run starts the pump loops; afterwards the field is
// read-only.
func (t *doubaoUsageTap) setPipe(pipe *realtimepipe.Pipe) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pipe = pipe
}

func (t *doubaoUsageTap) OnTargetFrame(frame realtimepipe.Frame) {
	if frame.Opcode != websocket.TextMessage {
		return
	}
	var wire struct {
		Type              string `json:"type"`
		PartialTranscript string `json:"partial_transcript"`
		Transcript        string `json:"transcript"`
		Usage             struct {
			AudioDurationMs *float64 `json:"audio_duration_ms"`
		} `json:"usage"`
		Error struct {
			Type    string `json:"type"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := common.Unmarshal(frame.Payload, &wire); err != nil {
		return
	}

	if wire.Type == doubaoEventError || wire.Type == doubaoEventSessionFailed {
		detail := wire.Error.Message
		if detail == "" {
			detail = wire.Error.Code
		}
		if detail == "" {
			detail = wire.Type
		}
		t.mu.Lock()
		pipe := t.pipe
		t.mu.Unlock()
		if pipe != nil {
			pipe.EmitGatewayError(classifyDoubaoUpstreamError(wire.Error.Type), detail)
		}
		return
	}

	if wire.Type == doubaoEventTranscriptionCompleted && wire.Transcript != "" {
		t.mu.Lock()
		t.transcript = wire.Transcript
		t.mu.Unlock()
	}

	if wire.Usage.AudioDurationMs == nil {
		return
	}
	ms := *wire.Usage.AudioDurationMs
	if ms < 0 {
		ms = 0
	}
	source := dto.AsrUsageSourceStream
	if wire.Type == doubaoEventSessionClosed {
		source = dto.AsrUsageSourceFinal
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.usage.DurationSeconds = ms / 1000
	t.usage.Source = source
	t.seen = true
}

// Usage returns the tracked usage and whether any usage-bearing event was
// seen.
func (t *doubaoUsageTap) Usage() (dto.AsrUsage, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.usage, t.seen
}

// Transcript returns the latest completed transcription text collected from
// the upstream stream.
func (t *doubaoUsageTap) Transcript() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.transcript
}

// classifyDoubaoUpstreamError maps an upstream error type onto the six
// gateway-side categories. The upstream enumeration is not exhaustively
// documented; unknown types fail safe to upstream_unavailable, and the real
// enumeration accumulates during joint debugging like the ali family's.
func classifyDoubaoUpstreamError(errType string) string {
	t := strings.ToLower(errType)
	switch {
	case strings.Contains(t, "auth"):
		return doubaoErrInvalidAuthorization
	case strings.Contains(t, "rate"), strings.Contains(t, "throttl"):
		return doubaoErrRateLimited
	case strings.Contains(t, "quota"), strings.Contains(t, "insufficient"), strings.Contains(t, "balance"):
		return doubaoErrInsufficientQuota
	case strings.Contains(t, "timeout"):
		return doubaoErrTimeout
	case strings.Contains(t, "invalid"), strings.Contains(t, "param"):
		return doubaoErrInvalidParameter
	default:
		return doubaoErrUpstreamUnavailable
	}
}

// doubaoErrorKind maps a pipe-terminal failure onto the six gateway error
// categories. Upstream-originated errors are handled in the tap; clean
// endings never reach it.
func doubaoErrorKind(err error) string {
	switch {
	case errors.Is(err, realtimepipe.ErrIdleTimeout), errors.Is(err, realtimepipe.ErrMaxDuration):
		return doubaoErrTimeout
	case errors.Is(err, realtimepipe.ErrFrameTooLarge),
		errors.Is(err, realtimepipe.ErrUpstreamByteLimit),
		errors.Is(err, realtimepipe.ErrDownstreamByteLimit):
		return doubaoErrRateLimited
	default:
		return doubaoErrUpstreamUnavailable
	}
}

// buildDoubaoErrorFrame renders the gateway-side failure frame the client
// receives before the socket closes: the Doubao error-event shape with the
// gateway's own six-category code and a client-safe detail.
func buildDoubaoErrorFrame(kind string, detail string) realtimepipe.Frame {
	frame := struct {
		Type  string `json:"type"`
		Error struct {
			Type    string `json:"type"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}{}
	frame.Type = doubaoEventError
	frame.Error.Type = kind
	frame.Error.Code = kind
	frame.Error.Message = detail
	encoded, err := common.Marshal(frame)
	if err != nil {
		return realtimepipe.Frame{Opcode: websocket.TextMessage, Payload: []byte(`{"type":"error","error":{"type":"upstream_unavailable","code":"upstream_unavailable","message":""}}`)}
	}
	return realtimepipe.Frame{Opcode: websocket.TextMessage, Payload: encoded}
}

// doubaoGuardConfig returns the guard set applied to every Doubao ASR pipe
// (D-11), mirroring the ali family values. It is a variable so settings
// plumbing and tests can substitute values without touching the pipe core.
var doubaoGuardConfig = func() realtimepipe.Guards {
	return realtimepipe.Guards{
		ReadLimit:       256 * 1024,
		IdleTimeout:     60 * time.Second,
		MaxConnDuration: time.Duration(relaycommon.MaxTaskDurationSeconds) * time.Second,
	}
}
