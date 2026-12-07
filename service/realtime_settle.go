package service

import (
	"fmt"
	"reflect"
	"time"

	"github.com/QuantumNous/new-api/common"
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
// family. A new family joins by adding one row here; relay/websocket.go only
// looks rows up and carries no settlement logic.
var realtimeSettlers = map[reflect.Type]RealtimeSettleFunc{
	reflect.TypeFor[*dto.RealtimeUsage](): SettleOpenAIRealtime,
	reflect.TypeFor[*dto.AsrUsage]():      SettleAsrRealtime,
}

// RealtimeSettleRegistry returns the settlement registry for the WssHelper
// seam lookup in relay/websocket.go. Treat the map as read-only.
func RealtimeSettleRegistry() map[reflect.Type]RealtimeSettleFunc {
	return realtimeSettlers
}

// SettleRealtime dispatches one finished realtime session through the
// registry. An unregistered usage payload fails closed with an
// invalid-api-type error instead of panicking on a bare type assertion.
func SettleRealtime(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage any) *types.NewAPIError {
	settler, ok := realtimeSettlers[reflect.TypeOf(usage)]
	if !ok || settler == nil {
		return invalidRealtimeUsageError(usage)
	}
	return settler(ctx, relayInfo, usage)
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
// fallback facts carry what the gateway measured; byte-level facts arrive
// once the pipe surfaces them (06-04 wiring), until then the flat tier and
// the connection length drive the estimate.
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
