package service

import (
	"fmt"
	"reflect"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
)

// RealtimeSettleFunc is the unified settlement signature every realtime
// family registers (OCP seam 1). It settles one finished session from its
// usage payload and returns a client-safe error when settlement itself must
// fail the session (fail-closed billing).
type RealtimeSettleFunc func(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage any) *types.NewAPIError

// realtimeSettlers is the realtime settlement registry: one row per usage
// payload family. It doubles as the fallback for channels whose ApiType has
// no ApiType-keyed row below. relay/websocket.go only calls SettleRealtime /
// SettleRealtimeOnError and carries no settlement logic.
var realtimeSettlers = map[reflect.Type]RealtimeSettleFunc{
	reflect.TypeFor[*dto.RealtimeUsage](): SettleOpenAIRealtime,
	reflect.TypeFor[*dto.AsrUsage]():      SettleAsrRealtime,
}

// realtimeSettlersByApiType registers one row per realtime-speaking ApiType
// (OCP seam 1, three families: OpenAI / ali bailian / Doubao). The ASR
// families share one usage payload (dto.AsrUsage — ali bailian feeds it from
// its upstream usage frames, Doubao converts usage.audio_duration_ms to
// DurationSeconds in its tap), so they join by ApiType instead of payload
// type and settle through the same PostAsrConsumeQuota strategy table. A new
// realtime family that reuses an existing payload registers here; a new
// payload shape adds a row to realtimeSettlers too.
var realtimeSettlersByApiType = map[int]RealtimeSettleFunc{
	constant.APITypeOpenAI:        SettleOpenAIRealtime,
	constant.APITypeAliBailianASR: SettleAsrRealtime,
	constant.APITypeVolcDoubaoASR: SettleAsrRealtime,
}

// lookupRealtimeSettler resolves the settler for one session: the ApiType
// row wins when the channel registers one, otherwise the payload-type row
// applies. Both layers point at the same settler for a family, so dispatch
// never changes behavior — only which registration a new family must touch.
func lookupRealtimeSettler(relayInfo *relaycommon.RelayInfo, usage any) (RealtimeSettleFunc, bool) {
	if relayInfo != nil {
		if settler, ok := realtimeSettlersByApiType[relayInfo.ApiType]; ok && settler != nil {
			return settler, true
		}
	}
	settler, ok := realtimeSettlers[reflect.TypeOf(usage)]
	if ok && settler != nil {
		return settler, true
	}
	return nil, false
}

// SettleRealtime dispatches one finished realtime session through the
// registry. An unregistered usage payload fails closed with an
// invalid-api-type error instead of panicking on a bare type assertion.
func SettleRealtime(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage any) *types.NewAPIError {
	settler, ok := lookupRealtimeSettler(relayInfo, usage)
	if !ok {
		return invalidRealtimeUsageError(usage)
	}
	return settler(ctx, relayInfo, usage)
}

// SettleRealtimeOnError settles one realtime session whose relay ended in an
// error but that still produced a usage payload. A guard-tripped ASR session
// consumed upstream compute and must not end unbilled just because the pipe
// returned a terminal error; the relay error stays the session result and a
// settlement failure is logged, never replaces it. A nil payload (every
// OpenAI realtime error path) and unregistered payloads do nothing.
func SettleRealtimeOnError(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage any) {
	if usage == nil {
		return
	}
	settler, ok := lookupRealtimeSettler(relayInfo, usage)
	if !ok {
		return
	}
	if err := settler(ctx, relayInfo, usage); err != nil {
		logger.LogError(ctx, common.LogText("realtime settlement after session error failed: %s", err.Error()))
	}
}

func invalidRealtimeUsageError(usage any) *types.NewAPIError {
	return types.NewError(
		fmt.Errorf("invalid api type: no settlement registered for realtime usage %T", usage),
		types.ErrorCodeInvalidApiType,
		types.ErrOptionWithSkipRetry(),
	)
}

// SettleOpenAIRealtime keeps the previous WssHelper settlement behavior
// unchanged: PostWssConsumeQuota on the upstream model name.
func SettleOpenAIRealtime(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage any) *types.NewAPIError {
	realtimeUsage, ok := usage.(*dto.RealtimeUsage)
	if !ok {
		return invalidRealtimeUsageError(usage)
	}
	PostWssConsumeQuota(ctx, relayInfo, relayInfo.UpstreamModelName, realtimeUsage, nil)
	return nil
}

// SettleAsrRealtime settles an ASR session through the ASR billing strategy
// table. The session has already ended, so a fail-closed billing error
// surfaces as the relay result instead of a free session (D-03). Disconnect
// fallback facts carry what the gateway measured; byte-level gateway facts
// (forwarded bytes, declared format) arrive on the usage payload from the
// pipe (06-04 wiring) and drive the fallback byte tier.
func SettleAsrRealtime(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage any) *types.NewAPIError {
	asrUsage, ok := usage.(*dto.AsrUsage)
	if !ok {
		return invalidRealtimeUsageError(usage)
	}
	facts := AsrFallbackFacts{ConnectionSeconds: time.Since(relayInfo.StartTime).Seconds()}
	if err := PostAsrConsumeQuota(ctx, relayInfo, asrUsage, facts); err != nil {
		logger.LogError(ctx, common.LogText("asr realtime settlement failed: %s", err.Error()))
		return types.NewError(err, types.ErrorCodeModelPriceError, types.ErrOptionWithSkipRetry())
	}
	return nil
}
