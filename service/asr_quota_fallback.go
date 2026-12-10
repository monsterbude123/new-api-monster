package service

import (
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

// AsrFallbackFacts carries the gateway-side facts the disconnect fallback
// grades on (D-07). All of them are gateway-measured or client-declared at
// run-task; none are attacker-controlled afterwards.
type AsrFallbackFacts struct {
	// BytesForwarded counts audio bytes the gateway forwarded upstream.
	BytesForwarded int64
	// DeclaredSampleRate is the run-task sample rate in Hz. It is kept for
	// audit context only: the estimate below never reads it, because the
	// client controls the declaration (R1-B/W).
	DeclaredSampleRate int
	// DeclaredFormat is the run-task audio format.
	DeclaredFormat string
	// ConnectionSeconds is the gateway-measured session length.
	ConnectionSeconds float64
}

// Fallback reason codes recorded with the estimate in the consume log's
// admin scope.
const (
	// AsrFallbackByteEstimate marks the declared-PCM byte estimate tier.
	AsrFallbackByteEstimate = "byte_estimate"
	// AsrFallbackFlatEstimate marks the flat pre-consume estimate tier.
	AsrFallbackFlatEstimate = "flat_estimate"
)

// asrByteEstimateFormats are the declared formats whose byte math is honest
// 16-bit PCM (D-07 whitelist).
var asrByteEstimateFormats = map[string]struct{}{
	"pcm": {},
	"wav": {},
}

// asrByteEstimateRateHz is the fixed tier-1 divisor rate: the whitelist's
// lower bound (D-07, R1-B/W adjudication). The client-declared sample rate is
// never used here — declaring 48000 while streaming 8000 Hz audio would
// otherwise under-charge multiples — and the connection-seconds clamp already
// bounds the estimate for sessions pacing at or faster than real time.
const asrByteEstimateRateHz = 8000

// EstimateAsrFallbackSeconds grades the disconnect fallback estimate (D-07).
// Tier 1 — declared 16-bit PCM (pcm/wav whitelist) — converts forwarded bytes
// at the fixed lower-bound rate: bytes / (8000 × 2). The declared sample rate
// is deliberately not read (R1-B/W); the connection-seconds clamp keeps the
// estimate from exceeding what the session actually held. Tier 2 — everything
// else — falls back to the flat pre-consume estimate. Both tiers clamp to the
// gateway-measured connection seconds and the session duration cap. Returns
// the estimate and the reason code recorded with it.
func EstimateAsrFallbackSeconds(facts AsrFallbackFacts) (float64, string) {
	reason := AsrFallbackFlatEstimate
	seconds := float64(DefaultAsrPreConsumeEstimateSeconds)
	_, formatOK := asrByteEstimateFormats[facts.DeclaredFormat]
	if formatOK && facts.BytesForwarded > 0 {
		seconds = float64(facts.BytesForwarded) / (float64(asrByteEstimateRateHz) * 2)
		reason = AsrFallbackByteEstimate
	}
	if facts.ConnectionSeconds < seconds {
		seconds = facts.ConnectionSeconds
	}
	return min(seconds, asrDurationCapSeconds()), reason
}

// PostAsrConsumeQuota settles one finished ASR realtime session through the
// strategy table (service/asr_quota.go): expression-priced models settle the
// frozen snapshot via TryTieredSettle (the same pre-consume the standard
// relay path prepared), per-second models bill capped speech duration at the
// USD-per-second price, token models bill upstream tokens at the configured
// ratios. When the session produced no upstream usage at all (empty
// AsrUsage.Source), the graded fallback duration stands in and its reason is
// recorded. A per-second model whose upstream duration is non-positive
// settles at zero with an audit line instead of entering the ratio map —
// AddOtherRatio would silently drop such a value and hide the anomaly (D-06).
// Fail-closed pricing returns an error and bills nothing (D-03). It never
// charges a negative amount: every conversion saturates through
// QuotaFromDecimalChecked with the clamp audited.
func PostAsrConsumeQuota(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage *dto.AsrUsage, fallback AsrFallbackFacts) error {
	modelName := relayInfo.OriginModelName
	strategy, err := resolveAsrBillingStrategy(relayInfo)
	if err != nil {
		logger.LogError(ctx, common.LogText("asr settlement refused, session not billed (fail-closed): %s", err.Error()))
		return err
	}

	usageKnown := usage != nil && usage.Source != ""
	durationSeconds := 0.0
	inputTokens, outputTokens := 0, 0
	fallbackReason := ""
	var logContent []*common.Message
	if usageKnown {
		durationSeconds = usage.DurationSeconds
		// Upstream token counts are unvalidated input; a negative value must
		// never drive a negative charge (billing invariant — the saturating
		// quota conversions let in-range negatives through). Clamp to zero.
		if usage.InputTokens < 0 || usage.OutputTokens < 0 {
			logger.LogWarn(ctx, common.LogText("asr settlement clamped negative upstream tokens to zero: input=%d output=%d user=%d model=%s",
				usage.InputTokens, usage.OutputTokens, relayInfo.UserId, modelName))
		}
		inputTokens = max(usage.InputTokens, 0)
		outputTokens = max(usage.OutputTokens, 0)
	} else if usage != nil && usage.ForwardedBytes <= 0 {
		// Zero-traffic session per the gateway-measured usage payload: the
		// client pushed nothing forwardable (e.g. a rejected run-task, or
		// the idle guard cutting a silent client). The fallback tiers would
		// estimate speech that never happened; settle zero and say why.
		// A nil usage keeps the caller-supplied facts authoritative.
		logger.LogWarn(ctx, common.LogText("asr zero-traffic session settled at zero: user=%d model=%s",
			relayInfo.UserId, modelName))
		logContent = append(logContent, common.NewMessage("ASR session settled at zero: no audio reached the upstream", nil))
	} else {
		// The pipe surfaces its gateway-measured facts on the usage payload
		// (06-04 wiring); they are the production source for the byte tier.
		// The declared sample rate is audit-only and is never read here —
		// the client controls the declaration (D-07 R1-B/W).
		if usage != nil && usage.ForwardedBytes > 0 {
			fallback.BytesForwarded = usage.ForwardedBytes
		}
		if usage != nil && usage.DeclaredFormat != "" {
			fallback.DeclaredFormat = usage.DeclaredFormat
		}
		durationSeconds, fallbackReason = EstimateAsrFallbackSeconds(fallback)
		logger.LogWarn(ctx, common.LogText("asr session ended without upstream usage, fallback estimate applied: reason=%s seconds=%.3f user=%d model=%s",
			fallbackReason, durationSeconds, relayInfo.UserId, modelName))
	}

	if cap := asrDurationCapSeconds(); durationSeconds > cap {
		logger.LogWarn(ctx, common.LogText("asr speech duration capped: %.3f -> %.3f user=%d model=%s", durationSeconds, cap, relayInfo.UserId, modelName))
		durationSeconds = cap
	}

	quota := 0
	completionRatio := 0.0
	var tieredResult *billingexpr.TieredResult
	switch {
	case strategy.tiered:
		// The 模型定价 UI's expression is the billing contract: evaluate the
		// frozen snapshot on the session's actual tokens (PostWssConsumeQuota
		// precedent). A session without upstream usage converts the fallback
		// duration at the shared duration→token rate first, so forwarded
		// audio never rides free on a token-priced expression.
		if !usageKnown {
			tokens, clamp := AudioDurationMsToTokens(int64(durationSeconds * 1000))
			noteQuotaClamp(relayInfo, clamp)
			inputTokens, outputTokens = tokens, 0
		}
		tieredOk, tieredQuota, tieredRes := TryTieredSettle(relayInfo, billingexpr.TokenParams{
			P:   float64(inputTokens),
			C:   float64(outputTokens),
			Len: float64(inputTokens),
		})
		if !tieredOk {
			return fmt.Errorf("ASR model %s bills by pricing expression but no billing snapshot was prepared", modelName)
		}
		quota = tieredQuota
		tieredResult = tieredRes
		logContent = append(logContent, common.NewMessage("ASR billed by pricing expression", nil))
	case strategy.perSecond:
		// D-06: a non-positive upstream duration never enters the ratio map;
		// settle zero and say why on the log.
		if usageKnown && usage.DurationSeconds <= 0 {
			logger.LogError(ctx, common.LogText("asr session reported a non-positive speech duration, settling at zero: duration=%f user=%d model=%s",
				usage.DurationSeconds, relayInfo.UserId, modelName))
			logContent = append(logContent, common.NewMessage("ASR session settled at zero: upstream reported a non-positive speech duration", nil))
			durationSeconds = 0
		} else {
			if durationSeconds > 0 {
				relayInfo.PriceData.AddOtherRatio("seconds", durationSeconds)
			}
			quotaDecimal := decimal.NewFromFloat(durationSeconds).
				Mul(decimal.NewFromFloat(strategy.modelPrice)).
				Mul(decimal.NewFromFloat(strategy.groupRatio)).
				Mul(decimal.NewFromFloat(common.QuotaPerUnit))
			var clamp *common.QuotaClamp
			quota, clamp = common.QuotaFromDecimalChecked(quotaDecimal)
			noteQuotaClamp(relayInfo, clamp)
			logContent = append(logContent, common.NewMessage("ASR billed per second: speech duration {{duration_seconds}} s at {{model_price}} USD/s, group ratio {{group_ratio}}", map[string]any{
				"duration_seconds": durationSeconds,
				"model_price":      strategy.modelPrice,
				"group_ratio":      strategy.groupRatio,
			}))
		}
	default:
		completionRatio = ratio_setting.GetCompletionRatio(modelName)
		if !usageKnown {
			// No upstream tokens either: the graded duration converts at the
			// same duration→token convention the transcription path uses.
			tokens, clamp := AudioDurationMsToTokens(int64(durationSeconds * 1000))
			noteQuotaClamp(relayInfo, clamp)
			inputTokens, outputTokens = tokens, 0
		}
		quotaDecimal := decimal.NewFromInt(int64(inputTokens)).
			Add(decimal.NewFromInt(int64(outputTokens)).Mul(decimal.NewFromFloat(completionRatio))).
			Mul(decimal.NewFromFloat(strategy.modelRatio)).
			Mul(decimal.NewFromFloat(strategy.groupRatio))
		var clamp *common.QuotaClamp
		quota, clamp = common.QuotaFromDecimalChecked(quotaDecimal)
		noteQuotaClamp(relayInfo, clamp)
		logContent = append(logContent, common.NewMessage("ASR billed per token: model ratio {{model_ratio}}, completion ratio {{completion_ratio}}, group ratio {{group_ratio}}", map[string]any{
			"model_ratio":      strategy.modelRatio,
			"completion_ratio": completionRatio,
			"group_ratio":      strategy.groupRatio,
		}))
	}

	useTimeSeconds := time.Now().Unix() - relayInfo.StartTime.Unix()
	tokenName := ctx.GetString("token_name")

	model.UpdateUserUsedQuotaAndRequestCount(relayInfo.UserId, quota)
	model.UpdateChannelUsedQuota(relayInfo.ChannelId, quota)
	if err := SettleBilling(ctx, relayInfo, quota); err != nil {
		logger.LogError(ctx, common.LogText("error settling billing: %s", err.Error()))
	}

	other := GenerateTextOtherInfo(ctx, relayInfo, strategy.modelRatio, strategy.groupRatio, completionRatio, 0, 0.0, strategy.modelPrice, relayInfo.PriceData.GroupRatioInfo.GroupSpecialRatio)
	if strategy.tiered {
		InjectTieredBillingInfo(other, relayInfo, tieredResult)
	}
	other.SetPublic("ws", true)
	if durationSeconds > 0 {
		other.SetPublic("asr_duration_seconds", durationSeconds)
	}
	if fallbackReason != "" {
		other.SetAdmin("fallback_reason", fallbackReason)
	}
	attachQuotaSaturation(ctx, relayInfo, other)
	model.RecordConsumeLog(ctx, relayInfo.UserId, model.RecordConsumeLogParams{
		ChannelId:        relayInfo.ChannelId,
		PromptTokens:     inputTokens,
		CompletionTokens: outputTokens,
		ModelName:        modelName,
		TokenName:        tokenName,
		Quota:            quota,
		Content:          logContent,
		TokenId:          relayInfo.TokenId,
		UseTimeSeconds:   int(useTimeSeconds),
		IsStream:         relayInfo.IsStream,
		Group:            relayInfo.UsingGroup,
		Other:            other,
	})
	return nil
}
