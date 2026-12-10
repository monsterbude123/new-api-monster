package service

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// setupAsrConsumeTest swaps in an isolated in-memory SQLite main and log
// database for one test. The ASR settlement path reuses the existing consume
// log tables, so no schema is introduced here.
func setupAsrConsumeTest(t *testing.T) (*gorm.DB, *gorm.DB) {
	t.Helper()
	newDB := func() *gorm.DB {
		db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
		require.NoError(t, err)
		sqlDB, err := db.DB()
		require.NoError(t, err)
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
		return db
	}
	db, logDB := newDB(), newDB()
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMainType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	model.DB, model.LOG_DB = db, logDB
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMainType, oldLogType)
	})
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Channel{}))
	require.NoError(t, logDB.AutoMigrate(&model.Log{}))
	return db, logDB
}

// configureAsrPricingForTest replaces the global pricing maps for the test
// and restores the previous values afterwards.
func configureAsrPricingForTest(t *testing.T, priceJSON, ratioJSON, completionJSON string) {
	t.Helper()
	oldPrice := ratio_setting.ModelPrice2JSONString()
	oldRatio := ratio_setting.ModelRatio2JSONString()
	oldCompletion := ratio_setting.CompletionRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(oldPrice))
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(oldRatio))
		require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(oldCompletion))
	})
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(priceJSON))
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(ratioJSON))
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(completionJSON))
}

// newAsrConsumeSession creates the user/token/channel triple and a relay info
// wired for ASR settlement, cleaning every row up afterwards.
func newAsrConsumeSession(t *testing.T, db *gorm.DB, modelName string, priceData hosttypes.PriceData) (*gin.Context, *relaycommon.RelayInfo, model.User) {
	t.Helper()
	user := model.User{Username: "asr_consume_user", Quota: 10_000_000, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&user).Error)
	token := model.Token{UserId: user.Id, Key: "asr-consume-test-key", Name: "asr", RemainQuota: 10_000_000, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(&token).Error)
	channel := model.Channel{Name: "asr", Key: "unused", Status: common.ChannelStatusEnabled}
	require.NoError(t, db.Create(&channel).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Unscoped().Delete(&token).Error)
		require.NoError(t, db.Unscoped().Delete(&channel).Error)
		require.NoError(t, db.Unscoped().Delete(&user).Error)
	})

	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/realtime/asr", nil)
	info := &relaycommon.RelayInfo{
		UserId:          user.Id,
		TokenId:         token.Id,
		TokenKey:        token.Key,
		UsingGroup:      "default",
		UserGroup:       "default",
		OriginModelName: modelName,
		StartTime:       time.Now(),
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelId: channel.Id, UpstreamModelName: modelName},
		PriceData:       priceData,
	}
	return ctx, info, user
}

// asrConsumeLogRow returns the single consume log written for the user and
// asserts there is exactly one.
func asrConsumeLogRow(t *testing.T, logDB *gorm.DB, userId int) model.Log {
	t.Helper()
	var logs []model.Log
	require.NoError(t, logDB.Where("user_id = ? AND type = ?", userId, model.LogTypeConsume).Find(&logs).Error)
	require.Len(t, logs, 1, "exactly one consume log expected")
	return logs[0]
}

func asrConsumeLogOther(t *testing.T, row model.Log) map[string]any {
	t.Helper()
	var other map[string]any
	require.NoError(t, common.Unmarshal([]byte(row.Other), &other))
	return other
}

// TestAsrConsumeSettlement covers the strategy table's billing rows end to
// end: per-second duration at the USD/s price (capped), token settlement at
// configured ratios, seconds winning over a UsePrice flag, the zero-duration
// guard, and disconnect fallback settlement.
func TestAsrConsumeSettlement(t *testing.T) {
	db, logDB := setupAsrConsumeTest(t)
	configureAsrPricingForTest(t,
		`{"fun-asr-realtime": 0.00033}`,
		`{"asr-token-model": 2}`,
		`{"asr-token-model": 0.75}`,
	)

	for _, tc := range []struct {
		name               string
		modelName          string
		priceData          hosttypes.PriceData
		usage              *dto.AsrUsage
		fallback           AsrFallbackFacts
		wantQuota          int
		wantDuration       any // float64 recorded under asr_duration_seconds; nil = absent
		wantFallbackReason string
	}{
		{
			name:         "per-second bills capped speech duration",
			modelName:    "fun-asr-realtime",
			priceData:    hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
			usage:        &dto.AsrUsage{DurationSeconds: 2.5, Source: dto.AsrUsageSourceFinal},
			wantQuota:    413,
			wantDuration: 2.5,
		},
		{
			name:         "speech duration caps at the session limit",
			modelName:    "fun-asr-realtime",
			priceData:    hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
			usage:        &dto.AsrUsage{DurationSeconds: 7200, Source: dto.AsrUsageSourceFinal},
			wantQuota:    594000,
			wantDuration: 3600.0,
		},
		{
			name:      "token bills input and completion output",
			modelName: "asr-token-model",
			priceData: hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
			usage:     &dto.AsrUsage{InputTokens: 120, OutputTokens: 30, Source: dto.AsrUsageSourceStream},
			wantQuota: 285,
		},
		{
			name:         "seconds wins over a UsePrice flag",
			modelName:    "fun-asr-realtime",
			priceData:    hosttypes.PriceData{UsePrice: true, ModelPrice: 0.5, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
			usage:        &dto.AsrUsage{DurationSeconds: 2.5, Source: dto.AsrUsageSourceFinal},
			wantQuota:    413,
			wantDuration: 2.5,
		},
		{
			name:         "non-positive upstream duration settles zero",
			modelName:    "fun-asr-realtime",
			priceData:    hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
			usage:        &dto.AsrUsage{DurationSeconds: -1, Source: dto.AsrUsageSourceFinal},
			wantQuota:    0,
			wantDuration: nil,
		},
		{
			name:               "disconnect fallback flat tier settles per-second",
			modelName:          "fun-asr-realtime",
			priceData:          hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
			fallback:           AsrFallbackFacts{ConnectionSeconds: 30, DeclaredFormat: "mp3", DeclaredSampleRate: 44100},
			wantQuota:          4950,
			wantDuration:       30.0,
			wantFallbackReason: AsrFallbackFlatEstimate,
		},
		{
			name:               "disconnect fallback byte tier settles per-second",
			modelName:          "fun-asr-realtime",
			priceData:          hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
			fallback:           AsrFallbackFacts{BytesForwarded: 48000, DeclaredSampleRate: 16000, DeclaredFormat: "pcm", ConnectionSeconds: 100},
			wantQuota:          495,
			wantDuration:       3.0,
			wantFallbackReason: AsrFallbackByteEstimate,
		},
		{
			name:         "negative upstream tokens clamp to zero, never a credit",
			modelName:    "asr-token-model",
			priceData:    hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
			usage:        &dto.AsrUsage{InputTokens: -500, OutputTokens: -100, Source: dto.AsrUsageSourceStream},
			wantQuota:    0,
			wantDuration: nil,
		},
		{
			name:         "zero-traffic session settles zero without a fallback reason",
			modelName:    "fun-asr-realtime",
			priceData:    hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
			usage:        &dto.AsrUsage{Source: ""},
			wantQuota:    0,
			wantDuration: nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, info, user := newAsrConsumeSession(t, db, tc.modelName, tc.priceData)

			err := PostAsrConsumeQuota(ctx, info, tc.usage, tc.fallback)
			require.NoError(t, err)

			row := asrConsumeLogRow(t, logDB, user.Id)
			assert.Equal(t, tc.wantQuota, row.Quota)
			assert.Equal(t, tc.modelName, row.ModelName)
			wantPromptTokens, wantCompletionTokens := 0, 0
			if tc.usage != nil {
				// the settlement clamps negative upstream counts before logging
				wantPromptTokens, wantCompletionTokens = max(tc.usage.InputTokens, 0), max(tc.usage.OutputTokens, 0)
			}
			assert.Equal(t, wantPromptTokens, row.PromptTokens)
			assert.Equal(t, wantCompletionTokens, row.CompletionTokens)
			other := asrConsumeLogOther(t, row)
			if tc.wantDuration == nil {
				assert.NotContains(t, other, "asr_duration_seconds")
			} else {
				assert.Equal(t, tc.wantDuration, other["asr_duration_seconds"])
			}
			if tc.wantFallbackReason == "" {
				adminInfo, _ := other["admin_info"].(map[string]any)
				assert.NotContains(t, adminInfo, "fallback_reason")
			} else {
				adminInfo, ok := other["admin_info"].(map[string]any)
				require.True(t, ok)
				assert.Equal(t, tc.wantFallbackReason, adminInfo["fallback_reason"])
			}
		})
	}
}

// TestAsrConsumeFailClosed covers the strategy table's terminal row: a
// model whose pricing cannot bill an ASR session is refused and bills
// nothing (D-03).
func TestAsrConsumeFailClosed(t *testing.T) {
	db, logDB := setupAsrConsumeTest(t)
	// fun-asr-realtime carries only a token ratio here: a per-second model
	// without its per-second price must fail closed even though a ratio exists.
	configureAsrPricingForTest(t,
		`{"asr-priced-token-model": 0.5}`,
		`{"asr-token-model": 2, "fun-asr-realtime": 4}`,
		`{"asr-token-model": 0.75}`,
	)

	for _, tc := range []struct {
		name        string
		modelName   string
		priceData   hosttypes.PriceData
		wantErrPart string
	}{
		{
			name:        "unconfigured model is refused",
			modelName:   "asr-unconfigured-model",
			priceData:   hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
			wantErrPart: "no billing configuration",
		},
		{
			name:        "per-call price is refused on a token model",
			modelName:   "asr-priced-token-model",
			priceData:   hosttypes.PriceData{UsePrice: true, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
			wantErrPart: "per-call price does not apply",
		},
		{
			name:        "per-second model without per-second price is refused",
			modelName:   "fun-asr-realtime",
			priceData:   hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
			wantErrPart: "bills per second but has no per-second price",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, info, user := newAsrConsumeSession(t, db, tc.modelName, tc.priceData)

			err := PostAsrConsumeQuota(ctx, info, &dto.AsrUsage{DurationSeconds: 2.5, Source: dto.AsrUsageSourceFinal}, AsrFallbackFacts{})
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErrPart)

			var logs []model.Log
			require.NoError(t, logDB.Where("user_id = ? AND type = ?", user.Id, model.LogTypeConsume).Find(&logs).Error)
			assert.Empty(t, logs, "fail-closed sessions must not write a consume log")
		})
	}
}

// TestAsrConsumeTieredExpression covers the pricing-expression row (the
// 模型定价 UI's tiered_expr mode): settlement evaluates the frozen snapshot
// on the session's actual tokens, a usage-less session estimates its input
// tokens from the fallback duration, a duration-only family with a token
// expression is refused, and a missing snapshot fails closed.
func TestAsrConsumeTieredExpression(t *testing.T) {
	db, logDB := setupAsrConsumeTest(t)

	configureAsrTieredModel := func(t *testing.T, modelName string) {
		t.Helper()
		oldModes := map[string]string{"billing_setting.billing_mode": `{"` + modelName + `":"tiered_expr"}`}
		oldExprs := map[string]string{"billing_setting.billing_expr": `{"` + modelName + `":"tier(\"base\", p * 0.4 + c * 0.75)"}`}
		require.NoError(t, config.GlobalConfig.LoadFromDB(oldModes))
		require.NoError(t, config.GlobalConfig.LoadFromDB(oldExprs))
		t.Cleanup(func() {
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
				"billing_setting.billing_mode": `{"` + modelName + `":""}`,
				"billing_setting.billing_expr": `{"` + modelName + `":""}`,
			}))
		})
	}

	asrTieredSnapshot := func(modelName string) *billingexpr.BillingSnapshot {
		expr := `tier("base", p * 0.4 + c * 0.75)`
		return &billingexpr.BillingSnapshot{
			BillingMode:  billing_setting.BillingModeTieredExpr,
			ModelName:    modelName,
			ExprString:   expr,
			ExprHash:     billingexpr.ExprHashString(expr),
			GroupRatio:   1,
			QuotaPerUnit: common.QuotaPerUnit,
		}
	}

	t.Run("bills actual tokens through the snapshot", func(t *testing.T) {
		configureAsrTieredModel(t, "asr-expr-model")
		ctx, info, user := newAsrConsumeSession(t, db, "asr-expr-model", hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}})
		info.TieredBillingSnapshot = asrTieredSnapshot("asr-expr-model")

		// 1000 input and 500 output tokens at $0.4 / $0.75 per 1M tokens:
		// (1000*0.4 + 500*0.75) / 1e6 * 500000 = 387.5 → 388 (half-away).
		err := PostAsrConsumeQuota(ctx, info, &dto.AsrUsage{InputTokens: 1000, OutputTokens: 500, Source: dto.AsrUsageSourceStream}, AsrFallbackFacts{})
		require.NoError(t, err)

		row := asrConsumeLogRow(t, logDB, user.Id)
		assert.Equal(t, 388, row.Quota)
		assert.Equal(t, 1000, row.PromptTokens)
		assert.Equal(t, 500, row.CompletionTokens)
		other := asrConsumeLogOther(t, row)
		assert.Equal(t, "tiered_expr", other["billing_mode"])
		assert.Equal(t, "base", other["matched_tier"])
	})

	t.Run("usage-less session estimates input tokens from the fallback duration", func(t *testing.T) {
		configureAsrTieredModel(t, "asr-expr-model")
		ctx, info, user := newAsrConsumeSession(t, db, "asr-expr-model", hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}})
		info.TieredBillingSnapshot = asrTieredSnapshot("asr-expr-model")

		// 30 s flat estimate → 500 input tokens at the shared 1000 tokens/min
		// rate → 500*0.4 / 1e6 * 500000 = 100. A nil usage payload keeps the
		// caller-supplied fallback facts authoritative.
		err := PostAsrConsumeQuota(ctx, info, nil, AsrFallbackFacts{ConnectionSeconds: 30, DeclaredFormat: "mp3"})
		require.NoError(t, err)

		row := asrConsumeLogRow(t, logDB, user.Id)
		assert.Equal(t, 100, row.Quota)
		assert.Equal(t, 500, row.PromptTokens)
	})

	t.Run("per-second family with a token expression is refused", func(t *testing.T) {
		configureAsrTieredModel(t, "fun-asr-realtime")
		ctx, info, user := newAsrConsumeSession(t, db, "fun-asr-realtime", hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}})

		err := PostAsrConsumeQuota(ctx, info, &dto.AsrUsage{DurationSeconds: 2.5, Source: dto.AsrUsageSourceFinal}, AsrFallbackFacts{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "bills per second; configure a per-second ModelPrice")

		var logs []model.Log
		require.NoError(t, logDB.Where("user_id = ? AND type = ?", user.Id, model.LogTypeConsume).Find(&logs).Error)
		assert.Empty(t, logs, "refused sessions must not write a consume log")
	})

	t.Run("tiered mode without a snapshot fails closed", func(t *testing.T) {
		configureAsrTieredModel(t, "asr-expr-model")
		ctx, info, user := newAsrConsumeSession(t, db, "asr-expr-model", hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}})

		err := PostAsrConsumeQuota(ctx, info, &dto.AsrUsage{InputTokens: 1000, OutputTokens: 500, Source: dto.AsrUsageSourceStream}, AsrFallbackFacts{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no billing snapshot was prepared")

		var logs []model.Log
		require.NoError(t, logDB.Where("user_id = ? AND type = ?", user.Id, model.LogTypeConsume).Find(&logs).Error)
		assert.Empty(t, logs, "fail-closed sessions must not write a consume log")
	})
}

// TestAsrConsumeSaturationClamp verifies a saturated settle conversion clamps
// at the quota boundary and records the clamp on the log's admin scope.
func TestAsrConsumeSaturationClamp(t *testing.T) {
	db, logDB := setupAsrConsumeTest(t)
	configureAsrPricingForTest(t,
		`{"fun-asr-realtime": 1000000000}`,
		`{}`,
		`{}`,
	)
	ctx, info, user := newAsrConsumeSession(t, db, "fun-asr-realtime", hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}})

	err := PostAsrConsumeQuota(ctx, info, &dto.AsrUsage{DurationSeconds: 2.5, Source: dto.AsrUsageSourceFinal}, AsrFallbackFacts{})
	require.NoError(t, err)

	row := asrConsumeLogRow(t, logDB, user.Id)
	assert.Equal(t, common.MaxQuota, row.Quota)
	require.NotNil(t, info.QuotaClamp, "saturation should be noted on the relay info")
	other := asrConsumeLogOther(t, row)
	adminInfo, ok := other["admin_info"].(map[string]any)
	require.True(t, ok)
	saturation, ok := adminInfo["quota_saturation"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "QuotaFromDecimal", saturation["op"])
}

// TestAsrConsumeFallbackGrading pins the disconnect fallback tiers (D-07):
// declared 16-bit PCM (pcm/wav whitelist) converts forwarded bytes at the
// fixed lower-bound rate 8000 Hz — the declared sample rate is never read
// (R1-B/W) — everything else uses the flat estimate, and both clamp to the
// gateway-measured connection seconds and the session cap.
func TestAsrConsumeFallbackGrading(t *testing.T) {
	for _, tc := range []struct {
		name        string
		facts       AsrFallbackFacts
		wantSeconds float64
		wantReason  string
	}{
		{"pcm converts bytes at the fixed 8khz lower bound despite declaring 16khz", AsrFallbackFacts{BytesForwarded: 48000, DeclaredSampleRate: 16000, DeclaredFormat: "pcm", ConnectionSeconds: 100}, 3, AsrFallbackByteEstimate},
		{"wav converts bytes at the fixed 8khz lower bound", AsrFallbackFacts{BytesForwarded: 32000, DeclaredSampleRate: 8000, DeclaredFormat: "wav", ConnectionSeconds: 100}, 2, AsrFallbackByteEstimate},
		{"compressed format falls back to flat estimate", AsrFallbackFacts{BytesForwarded: 48000, DeclaredSampleRate: 16000, DeclaredFormat: "mp3", ConnectionSeconds: 100}, 60, AsrFallbackFlatEstimate},
		{"byte estimate clamps to connection seconds", AsrFallbackFacts{BytesForwarded: 1600000, DeclaredSampleRate: 16000, DeclaredFormat: "pcm", ConnectionSeconds: 10}, 10, AsrFallbackByteEstimate},
		{"flat estimate clamps to connection seconds", AsrFallbackFacts{DeclaredFormat: "opus", ConnectionSeconds: 5}, 5, AsrFallbackFlatEstimate},
		{"unknown connection length grades to zero", AsrFallbackFacts{BytesForwarded: 48000, DeclaredSampleRate: 16000, DeclaredFormat: "pcm", ConnectionSeconds: 0}, 0, AsrFallbackByteEstimate},
		{"no forwarded bytes falls back to flat estimate", AsrFallbackFacts{DeclaredSampleRate: 16000, DeclaredFormat: "pcm", ConnectionSeconds: 100}, 60, AsrFallbackFlatEstimate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seconds, reason := EstimateAsrFallbackSeconds(tc.facts)
			assert.Equal(t, tc.wantSeconds, seconds)
			assert.Equal(t, tc.wantReason, reason)
		})
	}

	// Reverse twin (R1-B/W): the declared sample rate must not move the
	// tier-1 result — declaring 48000 while streaming 8000 Hz audio grades
	// exactly like declaring 8000, byte tier included.
	t.Run("declared sample rate does not affect the tier-1 estimate", func(t *testing.T) {
		declared48000 := AsrFallbackFacts{BytesForwarded: 48000, DeclaredSampleRate: 48000, DeclaredFormat: "pcm", ConnectionSeconds: 100}
		declared8000 := AsrFallbackFacts{BytesForwarded: 48000, DeclaredSampleRate: 8000, DeclaredFormat: "pcm", ConnectionSeconds: 100}
		seconds48000, reason48000 := EstimateAsrFallbackSeconds(declared48000)
		seconds8000, reason8000 := EstimateAsrFallbackSeconds(declared8000)
		assert.Equal(t, seconds8000, seconds48000)
		assert.Equal(t, reason8000, reason48000)
		assert.Equal(t, 3.0, seconds48000)
		assert.Equal(t, AsrFallbackByteEstimate, reason48000)
	})
}

// TestAsrConsumePreConsume pins the flat pre-consume estimate per billing
// row and the fail-closed refusals.
func TestAsrConsumePreConsume(t *testing.T) {
	db, _ := setupAsrConsumeTest(t)
	configureAsrPricingForTest(t,
		`{"fun-asr-realtime": 0.00033}`,
		`{"asr-token-model": 2}`,
		`{"asr-token-model": 0.75}`,
	)

	for _, tc := range []struct {
		name        string
		modelName   string
		priceData   hosttypes.PriceData
		wantQuota   int
		wantErrPart string
	}{
		{
			name:      "per-second flat estimate charges sixty seconds",
			modelName: "fun-asr-realtime",
			priceData: hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
			wantQuota: 9900,
		},
		{
			name:      "token flat estimate converts sixty seconds at ratios",
			modelName: "asr-token-model",
			priceData: hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
			wantQuota: 2000,
		},
		{
			name:        "unconfigured model fails closed",
			modelName:   "asr-unconfigured-model",
			priceData:   hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
			wantErrPart: "no billing configuration",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, info, user := newAsrConsumeSession(t, db, tc.modelName, tc.priceData)

			quota, err := PreAsrConsumeQuota(ctx, info)
			if tc.wantErrPart != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErrPart)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantQuota, quota)

			balance, err := model.GetUserQuota(user.Id, false)
			require.NoError(t, err)
			assert.Equal(t, 10_000_000-tc.wantQuota, balance, "flat estimate must be charged up front")
		})
	}
}

// TestAsrConsumePreConsumeSaturated verifies a per-second flat estimate that
// would saturate fails pre-consume instead of wrapping into a small charge.
func TestAsrConsumePreConsumeSaturated(t *testing.T) {
	db, _ := setupAsrConsumeTest(t)
	configureAsrPricingForTest(t,
		`{"fun-asr-realtime": 1000000000000}`,
		`{}`,
		`{}`,
	)
	ctx, info, _ := newAsrConsumeSession(t, db, "fun-asr-realtime", hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}})

	quota, err := PreAsrConsumeQuota(ctx, info)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "quota conversion")
	assert.Equal(t, 0, quota)
}
