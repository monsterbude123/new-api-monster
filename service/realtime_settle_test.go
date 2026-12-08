package service

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRealtimeSettleDispatch drives the settlement registry directly: the
// OpenAI row must keep the previous WssHelper behavior, the ASR row must
// reach the ASR strategy table, and an unregistered payload must fail closed
// instead of panicking on a type assertion (D-12 seam 1).
func TestRealtimeSettleDispatch(t *testing.T) {
	db, logDB := setupAsrConsumeTest(t)
	configureAsrPricingForTest(t,
		`{"fun-asr-realtime": 0.00033}`,
		`{}`,
		`{"openai-settle-test": 1}`,
	)

	t.Run("OpenAI usage routes to the existing settlement behavior", func(t *testing.T) {
		ctx, info, user := newAsrConsumeSession(t, db, "openai-settle-test",
			hosttypes.PriceData{ModelRatio: 2, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}})
		usage := &dto.RealtimeUsage{
			TotalTokens:        10,
			InputTokens:        6,
			OutputTokens:       4,
			InputTokenDetails:  dto.InputTokenDetails{TextTokens: 6},
			OutputTokenDetails: dto.OutputTokenDetails{TextTokens: 4},
		}

		err := SettleRealtime(ctx, info, usage)
		require.Nil(t, err)

		row := asrConsumeLogRow(t, logDB, user.Id)
		assert.Equal(t, "openai-settle-test", row.ModelName)
		assert.Equal(t, 20, row.Quota, "(6 input + 4 output × completion 1) × ratio 2 × group 1")
		assert.Equal(t, 6, row.PromptTokens)
		assert.Equal(t, 4, row.CompletionTokens)
	})

	t.Run("AsrUsage routes to the ASR settlement strategy table", func(t *testing.T) {
		ctx, info, user := newAsrConsumeSession(t, db, "fun-asr-realtime",
			hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}})
		usage := &dto.AsrUsage{DurationSeconds: 2, Source: dto.AsrUsageSourceFinal}

		err := SettleRealtime(ctx, info, usage)
		require.Nil(t, err)

		row := asrConsumeLogRow(t, logDB, user.Id)
		assert.Equal(t, 330, row.Quota, "2 s × 0.00033 USD/s × 500000")
		other := asrConsumeLogOther(t, row)
		assert.Equal(t, 2.0, other["asr_duration_seconds"])
	})

	t.Run("unregistered usage fails closed as invalid api type", func(t *testing.T) {
		ctx, info, _ := newAsrConsumeSession(t, db, "openai-settle-test",
			hosttypes.PriceData{ModelRatio: 2, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}})

		apiErr := SettleRealtime(ctx, info, "not-a-usage")
		require.NotNil(t, apiErr)
		assert.Equal(t, types.ErrorCodeInvalidApiType, apiErr.GetErrorCode())

		var logs []model.Log
		require.NoError(t, logDB.Where("user_id = ?", 0).Find(&logs).Error)
		assert.Empty(t, logs)
	})
}

// TestSettleRealtimeOnError pins the error-exit settlement policy: a payload
// with a registered settler still settles even though the session ended in a
// relay error (a guard-tripped session must not end unbilled), while nil and
// unregistered payloads do nothing.
func TestSettleRealtimeOnError(t *testing.T) {
	db, logDB := setupAsrConsumeTest(t)
	configureAsrPricingForTest(t,
		`{"fun-asr-realtime": 0.00033}`,
		`{}`,
		`{"openai-settle-test": 1}`,
	)

	t.Run("nil payload does nothing", func(t *testing.T) {
		ctx, info, user := newAsrConsumeSession(t, db, "fun-asr-realtime",
			hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}})

		SettleRealtimeOnError(ctx, info, nil)

		var logs []model.Log
		require.NoError(t, logDB.Where("user_id = ?", user.Id).Find(&logs).Error)
		assert.Empty(t, logs)
	})

	t.Run("registered payload settles despite the session error", func(t *testing.T) {
		ctx, info, user := newAsrConsumeSession(t, db, "fun-asr-realtime",
			hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}})
		usage := &dto.AsrUsage{DurationSeconds: 2, Source: dto.AsrUsageSourceFinal}

		SettleRealtimeOnError(ctx, info, usage)

		row := asrConsumeLogRow(t, logDB, user.Id)
		assert.Equal(t, 330, row.Quota, "2 s × 0.00033 USD/s × 500000")
	})

	t.Run("unregistered payload does nothing", func(t *testing.T) {
		ctx, info, user := newAsrConsumeSession(t, db, "fun-asr-realtime",
			hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}})

		SettleRealtimeOnError(ctx, info, "not-a-usage")

		var logs []model.Log
		require.NoError(t, logDB.Where("user_id = ?", user.Id).Find(&logs).Error)
		assert.Empty(t, logs)
	})
}
