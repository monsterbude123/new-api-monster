package ali_bailian_asr

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/realtimepipe"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// Server-frame header events and client-frame header actions of the upstream
// protocol. Client commands ride header.action; server events ride
// header.event. Only run-task is special-cased below; every other client
// action (such as finish-task) passes through byte-identical.
const (
	asrActionRunTask = "run-task"

	asrEventTaskStarted     = "task-started"
	asrEventResultGenerated = "result-generated"
	asrEventTaskFinished    = "task-finished"
	asrEventTaskFailed      = "task-failed"
)

// Gateway-side error categories (D-10): the six fixed codes synthesized into
// error frames. Upstream error codes pass through untouched inside forwarded
// frames.
const (
	asrErrInvalidAuthorization = "invalid_authorization"
	asrErrRateLimited          = "rate_limited"
	asrErrInsufficientQuota    = "insufficient_quota"
	asrErrUpstreamUnavailable  = "upstream_unavailable"
	asrErrTimeout              = "timeout"
	asrErrInvalidParameter     = "invalid_parameter"
)

// asrMinSampleRate is the whitelist floor for the run-task sample rate.
const asrMinSampleRate = 8000

// asrAllowedFormats is the whitelist of upstream audio formats.
var asrAllowedFormats = map[string]struct{}{
	"pcm":   {},
	"wav":   {},
	"mp3":   {},
	"opus":  {},
	"speex": {},
	"aac":   {},
	"amr":   {},
}

// asrParamError is a run-task whitelist violation; the detail is a
// client-safe English sentence.
type asrParamError struct {
	detail string
}

func (e *asrParamError) Error() string {
	return "ali bailian asr: " + e.detail
}

// asrErrorKind maps a pipe-terminal failure onto the six gateway error
// categories. Upstream-originated and clean endings never reach it.
func asrErrorKind(err error) string {
	var paramErr *asrParamError
	switch {
	case errors.As(err, &paramErr):
		return asrErrInvalidParameter
	case errors.Is(err, realtimepipe.ErrIdleTimeout), errors.Is(err, realtimepipe.ErrMaxDuration):
		return asrErrTimeout
	case errors.Is(err, realtimepipe.ErrFrameTooLarge),
		errors.Is(err, realtimepipe.ErrUpstreamByteLimit),
		errors.Is(err, realtimepipe.ErrDownstreamByteLimit):
		return asrErrRateLimited
	default:
		return asrErrUpstreamUnavailable
	}
}

// buildAsrErrorFrame renders the gateway-side failure frame the client
// receives before the socket closes: the upstream terminal-error shape with
// the gateway's own error_code category.
func buildAsrErrorFrame(taskID string, kind string, detail string) realtimepipe.Frame {
	frame := struct {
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
	}{}
	frame.Header.TaskID = taskID
	frame.Header.Event = asrEventTaskFailed
	frame.Header.ErrorCode = kind
	frame.Header.ErrorMessage = detail
	encoded, err := common.Marshal(frame)
	if err != nil {
		return realtimepipe.Frame{Opcode: websocket.TextMessage, Payload: []byte(`{"header":{"event":"task-failed","error_code":"upstream_unavailable"},"payload":{"output":null,"usage":null}}`)}
	}
	return realtimepipe.Frame{Opcode: websocket.TextMessage, Payload: encoded}
}

// asrSession carries client session facts the error-frame builder echoes
// back.
type asrSession struct {
	mu     sync.Mutex
	taskID string
}

func (s *asrSession) setTaskID(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.taskID = id
}

func (s *asrSession) currentTaskID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.taskID
}

// validateAsrTaskParameters applies the run-task whitelist: the sample rate
// must stay at or above 8000 Hz and the audio format must be one the
// upstream accepts (D-08). Missing fields violate the whitelist.
func validateAsrTaskParameters(params map[string]any) error {
	rate, _ := params["sample_rate"].(float64)
	if rate < asrMinSampleRate {
		return &asrParamError{detail: fmt.Sprintf("invalid sample_rate: must be a number of at least %d", asrMinSampleRate)}
	}
	format, _ := params["format"].(string)
	if _, ok := asrAllowedFormats[format]; !ok {
		return &asrParamError{detail: "invalid format: must be one of pcm, wav, mp3, opus, speex, aac, amr"}
	}
	return nil
}

// asrFramePolicy is the run-task rewrite policy: the single client frame the
// gateway parses and re-encodes (model overwrite plus parameter whitelist).
// Every other frame — binary audio and all remaining text frames — passes
// through byte-identical. While it runs in the client read loop it also keeps
// the gateway-side session facts the disconnect fallback grades on: the
// forwarded byte count and the run-task declarations (D-07). OnClientFrame is
// the only writer and doAsrResponse reads after pipe.Run returns, so plain
// fields are safe.
type asrFramePolicy struct {
	upstreamModel string
	session       *asrSession

	// forwardedBytes counts every client frame handed to the pipe for
	// forwarding; a rejected run-task frame is subtracted again because it
	// never reaches the upstream.
	forwardedBytes int64
	// declaredSampleRate is audit-only: the fallback estimate never reads it.
	declaredSampleRate int
	// declaredFormat gates the fallback byte tier's PCM whitelist.
	declaredFormat string
}

func (p *asrFramePolicy) OnClientFrame(frame realtimepipe.Frame) (realtimepipe.Frame, error) {
	p.forwardedBytes += int64(len(frame.Payload))
	if frame.Opcode != websocket.TextMessage {
		return frame, nil
	}
	var root map[string]any
	if err := common.Unmarshal(frame.Payload, &root); err != nil {
		// Not protocol JSON: the upstream owns the rejection.
		return frame, nil
	}
	header, _ := root["header"].(map[string]any)
	if action, _ := header["action"].(string); action != asrActionRunTask {
		return frame, nil
	}
	if header != nil {
		if id, _ := header["task_id"].(string); id != "" {
			p.session.setTaskID(id)
		}
	}
	payload, _ := root["payload"].(map[string]any)
	params, _ := payload["task_parameters"].(map[string]any)
	if err := validateAsrTaskParameters(params); err != nil {
		p.forwardedBytes -= int64(len(frame.Payload))
		return frame, err
	}
	// Whitelist passed: the declarations are gateway-parsed facts now. The
	// sample rate is recorded for audit only (D-07).
	if rate, ok := params["sample_rate"].(float64); ok {
		p.declaredSampleRate = int(rate)
	}
	p.declaredFormat, _ = params["format"].(string)
	if p.upstreamModel != "" {
		if payload == nil {
			payload = make(map[string]any)
			root["payload"] = payload
		}
		payload["model"] = p.upstreamModel
	}
	encoded, err := common.Marshal(root)
	if err != nil {
		return frame, fmt.Errorf("ali bailian asr: re-encode run-task frame: %w", err)
	}
	return realtimepipe.Frame{Opcode: frame.Opcode, Payload: encoded}, nil
}

// asrUsageTap implements realtimepipe.UsageTap: it parses server text frames
// for the cumulative usage and tracks the latest observation, overridden by a
// usage-bearing terminal frame (D-05). Heartbeat frames carry no usage and
// are skipped naturally; they are detected explicitly so the tap stays
// honest about why a frame contributed nothing.
type asrUsageTap struct {
	mu    sync.Mutex
	usage dto.AsrUsage
	seen  bool
}

func (t *asrUsageTap) OnTargetFrame(frame realtimepipe.Frame) {
	if frame.Opcode != websocket.TextMessage {
		return
	}
	var wire struct {
		Header struct {
			Event string `json:"event"`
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
	if err := common.Unmarshal(frame.Payload, &wire); err != nil {
		return
	}
	if wire.Payload.Output.Sentence.Heartbeat {
		return
	}
	if len(wire.Payload.Usage) == 0 || string(wire.Payload.Usage) == "null" {
		return
	}
	// The usage object tolerates both billing semantics: a speech duration
	// for the per-second family and token counts for the token-billed one.
	// H2 联调首验 confirms the exact upstream field names.
	var parsed struct {
		Duration        *float64 `json:"duration"`
		DurationSeconds *float64 `json:"duration_seconds"`
		InputTokens     *int64   `json:"input_tokens"`
		OutputTokens    *int64   `json:"output_tokens"`
	}
	if err := common.Unmarshal(wire.Payload.Usage, &parsed); err != nil {
		return
	}
	source := dto.AsrUsageSourceStream
	if wire.Header.Event == asrEventTaskFinished {
		source = dto.AsrUsageSourceFinal
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if parsed.DurationSeconds != nil {
		t.usage.DurationSeconds = *parsed.DurationSeconds
	} else if parsed.Duration != nil {
		t.usage.DurationSeconds = *parsed.Duration
	}
	if parsed.InputTokens != nil {
		t.usage.InputTokens = int(*parsed.InputTokens)
	}
	if parsed.OutputTokens != nil {
		t.usage.OutputTokens = int(*parsed.OutputTokens)
	}
	t.usage.Source = source
	t.seen = true
}

// Usage returns the tracked usage and whether any usage frame was seen.
func (t *asrUsageTap) Usage() (dto.AsrUsage, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.usage, t.seen
}

// asrGuardConfig returns the guard set applied to every ASR pipe (D-11).
// It is a variable so settings plumbing and tests can substitute values
// without touching the pipe core. Byte limits default to disabled until the
// settings work lands tuned values; the guard struct already enforces them
// once configured.
var asrGuardConfig = func() realtimepipe.Guards {
	return realtimepipe.Guards{
		ReadLimit:       256 * 1024,
		IdleTimeout:     60 * time.Second,
		MaxConnDuration: time.Duration(relaycommon.MaxTaskDurationSeconds) * time.Second,
	}
}

// doAsrResponse backs Adaptor.DoResponse: it runs the ASR relay pipe. The
// upstream connection arrives in info.TargetWs (dialed by DoRequest before
// this call) and the client connection in info.ClientWs. It returns the
// session usage for settlement.
func (a *Adaptor) doAsrResponse(c *gin.Context, info *relaycommon.RelayInfo) (usage any, err *types.NewAPIError) {
	if info == nil || info.ClientWs == nil || info.TargetWs == nil {
		return nil, types.NewError(errors.New("ali bailian asr: invalid websocket connection"), types.ErrorCodeBadResponse)
	}
	ctx := context.Background()
	if c != nil && c.Request != nil {
		ctx = c.Request.Context()
	}
	upstreamModel := ""
	if info.ChannelMeta != nil {
		upstreamModel = info.UpstreamModelName
	}

	session := &asrSession{}
	tap := &asrUsageTap{}
	policy := &asrFramePolicy{upstreamModel: upstreamModel, session: session}
	pipe := realtimepipe.New(realtimepipe.Config{
		Client: info.ClientWs,
		Target: info.TargetWs,
		Policy: policy,
		Tap:    tap,
		ErrorFrame: func(kind string, detail string) realtimepipe.Frame {
			return buildAsrErrorFrame(session.currentTaskID(), kind, detail)
		},
		ErrorKind: asrErrorKind,
		Guards:    asrGuardConfig(),
	})

	pipeErr := pipe.Run(ctx)
	asrUsage, _ := tap.Usage()
	// Gateway-measured session facts ride the usage payload to settlement
	// (D-07): the forwarded byte count feeds the fallback's byte tier, the
	// declared format gates its PCM whitelist, the declared sample rate is
	// audit-only.
	asrUsage.ForwardedBytes = policy.forwardedBytes
	asrUsage.DeclaredSampleRate = policy.declaredSampleRate
	asrUsage.DeclaredFormat = policy.declaredFormat
	if pipeErr != nil {
		return &asrUsage, types.NewError(pipeErr, types.ErrorCodeBadResponse)
	}
	return &asrUsage, nil
}
