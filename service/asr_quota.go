package service

import (
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

// MaxAsrAudioSeconds caps the billable speech duration of one ASR realtime
// session (D-06). The effective cap is the smaller of this and the shared
// relaycommon.MaxTaskDurationSeconds. Both default to 3600 for now; settings
// plumbing can turn this into an operator-tunable value later.
const MaxAsrAudioSeconds = 3600

// DefaultAsrPreConsumeEstimateSeconds is the flat session-length estimate the
// ASR pre-consume charges before any upstream usage arrives, and the flat
// tier of the disconnect fallback grading (D-07).
const DefaultAsrPreConsumeEstimateSeconds = 60

// asrDurationCapSeconds is the effective billable-duration cap shared by
// upstream usage and fallback estimates (D-06).
func asrDurationCapSeconds() float64 {
	return min(float64(relaycommon.MaxTaskDurationSeconds), float64(MaxAsrAudioSeconds))
}

// asrBillingStrategy is one resolved row of the ASR settlement strategy
// table (D-04): models priced by a billing expression (the 模型定价 UI)
// settle through the frozen snapshot, per-second models bill capped speech
// duration at the USD-per-second ModelPrice, and every other ASR model bills
// upstream tokens at the configured model ratio. All rows apply the group
// ratio.
type asrBillingStrategy struct {
	tiered     bool    // pricing-expression row: settle via TryTieredSettle
	perSecond  bool    // USD-per-second row
	modelPrice float64 // USD per second, per-second rows only
	modelRatio float64 // quota per token, token rows only
	groupRatio float64
}

// resolveAsrBillingStrategy resolves the settlement semantics for one ASR
// session. Predicate order is fixed: expression → seconds → token →
// fail-closed. The returned error names why the model cannot bill an ASR
// session; callers must fail closed instead of settling for free (D-03).
// GetModelRatio's ok=false return means unconfigured (its 37.5 companion
// value is the self-use fallback, never a configured price).
func resolveAsrBillingStrategy(relayInfo *relaycommon.RelayInfo) (asrBillingStrategy, error) {
	modelName := relayInfo.OriginModelName
	perSecond := model.IsPerSecondASRModel(modelName)
	price, priceOK := ratio_setting.GetModelPrice(modelName, false)
	modelRatio, ratioOK, _ := ratio_setting.GetModelRatio(modelName)
	usePrice := relayInfo.PriceData.UsePrice
	tieredExpr := billing_setting.GetBillingMode(modelName) == billing_setting.BillingModeTieredExpr

	switch {
	case tieredExpr && perSecond:
		// A token expression cannot bill a duration-only family: with no
		// upstream tokens it evaluates to zero and the session rides free.
		return asrBillingStrategy{}, fmt.Errorf("ASR model %s bills per second; configure a per-second ModelPrice instead of a token pricing expression", modelName)
	case tieredExpr:
		// The 模型定价 UI's expression is the billing contract; settlement
		// evaluates the snapshot the standard pre-consume froze. No legacy
		// ratio or price participates on this row.
		return asrBillingStrategy{tiered: true, groupRatio: relayInfo.PriceData.GroupRatioInfo.GroupRatio}, nil
	case perSecond && priceOK:
		// Seconds wins even when the model also carries a ratio or a UsePrice
		// flag: ModelPrice is the USD-per-second carrier for this family.
		return asrBillingStrategy{
			perSecond:  true,
			modelPrice: price,
			groupRatio: relayInfo.PriceData.GroupRatioInfo.GroupRatio,
		}, nil
	case !perSecond && ratioOK && !usePrice:
		return asrBillingStrategy{
			modelRatio: modelRatio,
			groupRatio: relayInfo.PriceData.GroupRatioInfo.GroupRatio,
		}, nil
	case perSecond:
		return asrBillingStrategy{}, fmt.Errorf("ASR model %s bills per second but has no per-second price configured", modelName)
	case usePrice:
		return asrBillingStrategy{}, fmt.Errorf("per-call price does not apply to ASR model %s; configure a per-second price or token ratios instead", modelName)
	default:
		return asrBillingStrategy{}, fmt.Errorf("ASR model %s has no billing configuration (per-second price or token ratio)", modelName)
	}
}

// PreAsrConsumeQuota charges the flat pre-consume estimate for one ASR
// realtime session before the connection is established. The estimate is the
// first DefaultAsrPreConsumeEstimateSeconds of speech at the session's
// billing semantics; an unconfigured or per-call-priced model fails closed
// instead of opening a free session (D-03), and a saturated estimate fails
// pre-consume instead of wrapping into a small charge. It returns the quota
// charged.
func PreAsrConsumeQuota(ctx *gin.Context, relayInfo *relaycommon.RelayInfo) (int, error) {
	strategy, err := resolveAsrBillingStrategy(relayInfo)
	if err != nil {
		logger.LogError(ctx, common.LogText("asr pre-consume refused (fail-closed): %s", err.Error()))
		return 0, err
	}

	userQuota, err := model.GetUserQuota(relayInfo.UserId, false)
	if err != nil {
		return 0, err
	}
	token, err := model.GetTokenById(relayInfo.TokenId)
	if err != nil {
		return 0, err
	}

	groupRatio := ratio_setting.GetGroupRatio(relayInfo.UsingGroup)
	if autoGroup, exists := common.GetContextKey(ctx, constant.ContextKeyAutoGroup); exists {
		groupRatio = ratio_setting.GetGroupRatio(autoGroup.(string))
		relayInfo.UsingGroup = autoGroup.(string)
	}
	if userGroupRatio, ok := ratio_setting.GetGroupGroupRatio(relayInfo.UserGroup, relayInfo.UsingGroup); ok {
		groupRatio = userGroupRatio
	}

	var estimate decimal.Decimal
	if strategy.perSecond {
		estimate = decimal.NewFromFloat(DefaultAsrPreConsumeEstimateSeconds).
			Mul(decimal.NewFromFloat(strategy.modelPrice)).
			Mul(decimal.NewFromFloat(groupRatio)).
			Mul(decimal.NewFromFloat(common.QuotaPerUnit))
	} else {
		estimateTokens, clamp := AudioDurationMsToTokens(DefaultAsrPreConsumeEstimateSeconds * 1000)
		if clamp != nil {
			return 0, clamp
		}
		estimate = decimal.NewFromInt(int64(estimateTokens)).
			Mul(decimal.NewFromFloat(strategy.modelRatio)).
			Mul(decimal.NewFromFloat(groupRatio))
	}

	quota, err := common.QuotaFromDecimalStrict(estimate)
	if err != nil {
		logger.LogError(ctx, common.LogText("asr pre-consume estimate saturated: %s", err.Error()))
		return 0, err
	}

	if userQuota < quota {
		return 0, fmt.Errorf("user quota is not enough, user quota: %s, need quota: %s", logger.FormatQuota(userQuota), logger.FormatQuota(quota))
	}
	if !token.UnlimitedQuota && token.RemainQuota < quota {
		return 0, fmt.Errorf("token quota is not enough, token remain quota: %s, need quota: %s", logger.FormatQuota(token.RemainQuota), logger.FormatQuota(quota))
	}

	if err := PostConsumeQuota(relayInfo, quota, 0, false); err != nil {
		return 0, err
	}
	logger.LogInfo(ctx, common.LogText("asr session pre-consume charged, quota: %d", quota))
	return quota, nil
}
