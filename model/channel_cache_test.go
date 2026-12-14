package model

import (
	"math/rand"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Priority-tier regression tests for GetRandomSatisfiedChannel (cache path)
// and GetChannel (DB fallback).
//
// Two contracts live in the selector:
//
//   - Legacy retry-index ladder (Fix A, see
//     .planning/debug/concurrency-priority-not-applied.md): with no prior
//     attempts recorded (tried empty), retry=N clamps against the ORIGINAL
//     priority tier count and must not skip intermediate tiers.
//   - Tier exhaustion (same-tier siblings first): with the request's tried
//     set (the use_channel trail) recorded, the highest tier that still holds
//     an untried candidate is spent before the ladder descends — an untried
//     sibling always beats the retry index; once every candidate is tried the
//     legacy clamp re-rolls from the bottom tier.

const priorityTestModel = "priority-tier-regression"

func newPriorityChannel(id int, priority int64, weight uint) Channel {
	return Channel{
		Id:       id,
		Type:     constant.ChannelTypeOpenAI,
		Key:      "key-" + strconv.Itoa(id),
		Status:   common.ChannelStatusEnabled,
		Name:     "ch-" + strconv.Itoa(id),
		Models:   priorityTestModel,
		Group:    "default",
		Priority: &priority,
		Weight:   &weight,
	}
}

// seedPriorityChannels inserts the three channels used by the priority-tier
// regression tests and rebuilds the in-memory cache.
func seedPriorityChannels(t *testing.T, ids [3]int, priorities [3]int64, weights [3]uint) {
	t.Helper()
	for i, id := range ids {
		ch := newPriorityChannel(id, priorities[i], weights[i])
		require.NoError(t, ch.Insert())
	}
	InitChannelCache()
}

// withMemoryCache flips MemoryCacheEnabled for the duration of the test.
func withMemoryCache(t *testing.T, enabled bool) {
	t.Helper()
	original := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = enabled
	t.Cleanup(func() {
		common.MemoryCacheEnabled = original
		InitChannelCache()
	})
	InitChannelCache()
}

// TestGetRandomSatisfiedChannel_PriorityRetryStepsThroughAllTiers is the core
// tier-stepping regression, driven by the tried set: singleton tiers step one
// by one as attempts accumulate — the next attempt lands on priority=50, then
// on priority=0. An untried sibling always beats the retry index: with the
// middle tier still untried, retry=2 stays there instead of skipping ahead.
func TestGetRandomSatisfiedChannel_PriorityRetryStepsThroughAllTiers(t *testing.T) {
	truncateTables(t)
	withMemoryCache(t, true)
	seedPriorityChannels(t, [3]int{100001, 100002, 100003}, [3]int64{100, 50, 0}, [3]uint{10, 10, 10})

	// retry=0 with no prior attempt — must pick the priority=100 channel.
	chosen, err := GetRandomSatisfiedChannel("default", priorityTestModel, 0, nil, nil)
	require.NoError(t, err)
	require.NotNil(t, chosen)
	assert.Equal(t, 100001, chosen.Id, "retry=0 must pick the highest-priority channel")

	// The priority=100 channel was tried: the ladder must step to priority=50.
	chosen, err = GetRandomSatisfiedChannel("default", priorityTestModel, 1, nil, []int{100001})
	require.NoError(t, err)
	require.NotNil(t, chosen)
	assert.Equal(t, 100002, chosen.Id,
		"with the highest-priority channel tried, the next attempt must step to the second tier (priority=50)")

	// The middle tier is still untried: retry=2 must NOT skip it — the
	// untried sibling beats the retry index (the pre-exhaustion retry-index
	// ladder landed on priority=0 here).
	chosen, err = GetRandomSatisfiedChannel("default", priorityTestModel, 2, nil, []int{100001})
	require.NoError(t, err)
	require.NotNil(t, chosen)
	assert.Equal(t, 100002, chosen.Id,
		"retry=2 with the middle tier untried must stay there — untried candidates beat the retry index")

	// The top two tiers are tried: the ladder reaches the bottom tier.
	chosen, err = GetRandomSatisfiedChannel("default", priorityTestModel, 2, nil, []int{100001, 100002})
	require.NoError(t, err)
	require.NotNil(t, chosen)
	assert.Equal(t, 100003, chosen.Id,
		"with the top two tiers tried the ladder must reach the bottom tier (priority=0)")
}

// TestGetRandomSatisfiedChannel_TriedSiblingsExhaustBeforeDescending is the
// same-tier-exhaustion regression: two channels share the top tier, and a
// request that already tried one of them must get the sibling — not descend to
// the bottom tier while the top tier still has an untried channel.
func TestGetRandomSatisfiedChannel_TriedSiblingsExhaustBeforeDescending(t *testing.T) {
	truncateTables(t)
	withMemoryCache(t, true)
	seedPriorityChannels(t, [3]int{107001, 107002, 107003}, [3]int64{100, 100, 0}, [3]uint{10, 10, 10})

	chosen, err := GetRandomSatisfiedChannel("default", priorityTestModel, 1, nil, []int{107001})
	require.NoError(t, err)
	require.NotNil(t, chosen)
	assert.Equal(t, 107002, chosen.Id,
		"with one top-tier channel tried, the sibling top-tier channel must be picked before descending")

	chosen, err = GetRandomSatisfiedChannel("default", priorityTestModel, 2, nil, []int{107001, 107002})
	require.NoError(t, err)
	require.NotNil(t, chosen)
	assert.Equal(t, 107003, chosen.Id,
		"with the whole top tier tried, the ladder must descend to the bottom tier")
}

// TestGetRandomSatisfiedChannel_AllTriedReRollsFromLegacyClamp guards the
// post-exhaustion boundary: once every candidate is in the tried set no
// untried tier exists, so the legacy retry-index clamp decides the layer —
// retry=99 clamps to the bottom tier and the pick is a re-roll instead of a
// selection failure, letting the relay spend its remaining retry budget.
func TestGetRandomSatisfiedChannel_AllTriedReRollsFromLegacyClamp(t *testing.T) {
	truncateTables(t)
	withMemoryCache(t, true)
	seedPriorityChannels(t, [3]int{109001, 109002, 109003}, [3]int64{100, 50, 0}, [3]uint{10, 10, 10})

	chosen, err := GetRandomSatisfiedChannel("default", priorityTestModel, 99, nil, []int{109001, 109002, 109003})
	require.NoError(t, err)
	require.NotNil(t, chosen, "with every candidate tried the legacy clamp must still re-roll a channel")
	assert.Equal(t, 109003, chosen.Id,
		"retry=99 with every candidate tried must clamp to the bottom tier (priority=0)")
}

// TestGetRandomSatisfiedChannel_RetryClampUsesOriginalTierCount guards the
// retry clamp boundary: retry >= len(uniquePriorities) must use the ORIGINAL
// (pre-exclusion) priority tier count, not the surviving (post-exclusion)
// count, otherwise a saturated request would silently under-utilise the
// remaining channels.
func TestGetRandomSatisfiedChannel_RetryClampUsesOriginalTierCount(t *testing.T) {
	truncateTables(t)
	withMemoryCache(t, true)
	seedPriorityChannels(t, [3]int{101001, 101002, 101003}, [3]int64{100, 50, 0}, [3]uint{10, 10, 10})

	// Exclude the two highest tiers so only priority=0 remains.
	// retry=99 must clamp to the highest-surviving tier, which is the
	// original third tier (priority=0) — proving the clamp used len=3 not len=1.
	chosen, err := GetRandomSatisfiedChannel("default", priorityTestModel, 99, nil, nil, 101001, 101002)
	require.NoError(t, err)
	require.NotNil(t, chosen)
	assert.Equal(t, 101003, chosen.Id,
		"retry=99 with the top two tiers excluded must clamp to the only remaining tier (priority=0)")
}

// TestGetRandomSatisfiedChannel_NormalPathUnchanged pins the pre-existing
// behavior with no exclusion and a small retry index: the fix must not change
// the existing one-tier / two-tier / three-tier-with-no-exclusion path.
func TestGetRandomSatisfiedChannel_NormalPathUnchanged(t *testing.T) {
	truncateTables(t)
	withMemoryCache(t, true)
	seedPriorityChannels(t, [3]int{102001, 102002, 102003}, [3]int64{100, 50, 0}, [3]uint{10, 10, 10})

	// No exclusion: retry=0..2 must each land on its original tier.
	chosen, err := GetRandomSatisfiedChannel("default", priorityTestModel, 0, nil, nil)
	require.NoError(t, err)
	require.NotNil(t, chosen)
	assert.Equal(t, 102001, chosen.Id)

	chosen, err = GetRandomSatisfiedChannel("default", priorityTestModel, 1, nil, nil)
	require.NoError(t, err)
	require.NotNil(t, chosen)
	assert.Equal(t, 102002, chosen.Id)

	chosen, err = GetRandomSatisfiedChannel("default", priorityTestModel, 2, nil, nil)
	require.NoError(t, err)
	require.NotNil(t, chosen)
	assert.Equal(t, 102003, chosen.Id)

	// retry=10 (well past len(uniquePriorities)=3) must clamp to the bottom tier.
	chosen, err = GetRandomSatisfiedChannel("default", priorityTestModel, 10, nil, nil)
	require.NoError(t, err)
	require.NotNil(t, chosen)
	assert.Equal(t, 102003, chosen.Id, "retry beyond the last tier must clamp to the bottom priority")
}

// TestGetRandomSatisfiedChannel_SamePriorityPicksByWeight is the same-priority
// weighted-random path: when several channels share the same priority tier
// the picker must still be governed by the weight (no regression to either the
// exclusion or the priority-tier fix).
func TestGetRandomSatisfiedChannel_SamePriorityPicksByWeight(t *testing.T) {
	truncateTables(t)
	withMemoryCache(t, true)
	seedPriorityChannels(t, [3]int{103001, 103002, 103003}, [3]int64{100, 100, 100}, [3]uint{1, 10, 100})

	rand.Seed(1)

	counts := map[int]int{103001: 0, 103002: 0, 103003: 0}
	for range 200 {
		chosen, err := GetRandomSatisfiedChannel("default", priorityTestModel, 0, nil, nil)
		require.NoError(t, err)
		require.NotNil(t, chosen)
		counts[chosen.Id]++
	}
	// weight 1:10:100 — the high-weight channel must dominate.
	assert.Greater(t, counts[103003], counts[103002],
		"high-weight channel should be picked more often than mid-weight")
	assert.Greater(t, counts[103002], counts[103001],
		"mid-weight channel should be picked more often than low-weight")
}

// TestGetRandomSatisfiedChannel_AllTiersExcludedReturnsNil guards the
// all-saturated boundary: when every channel is in the exclusion set the
// function must return (nil, nil) so the relay layer classifies the empty
// selection as "all channels saturated" upstream.
func TestGetRandomSatisfiedChannel_AllTiersExcludedReturnsNil(t *testing.T) {
	truncateTables(t)
	withMemoryCache(t, true)
	seedPriorityChannels(t, [3]int{105001, 105002, 105003}, [3]int64{100, 50, 0}, [3]uint{10, 10, 10})

	chosen, err := GetRandomSatisfiedChannel("default", priorityTestModel, 0, nil, nil, 105001, 105002, 105003)
	require.NoError(t, err)
	assert.Nil(t, chosen, "excluding every candidate must return nil")
}

// TestGetRandomSatisfiedChannel_AllZeroWeightsKeepTheTierReachable pins the
// all-zero-weight degradation branch of the picker: when every candidate's
// static weight is 0 the tier total is 0, so the picker smooths the tier to
// equal weights (each candidate contributes the same smoothing adjustment)
// instead of drawing against a zero total. Without that rule the random draw
// is always 0 and every request lands on the SAME candidate — the
// load-balancing degeneration reported in
// concurrency-test/REPORT-LOADBALANCE.md. The observable contract is that the
// selection still returns a channel and stays spread over the whole tier.
func TestGetRandomSatisfiedChannel_AllZeroWeightsKeepTheTierReachable(t *testing.T) {
	truncateTables(t)
	withMemoryCache(t, true)
	seedPriorityChannels(t, [3]int{106001, 106002, 106003}, [3]int64{100, 100, 100}, [3]uint{0, 0, 0})

	rand.Seed(1)

	counts := map[int]int{106001: 0, 106002: 0, 106003: 0}
	const draws = 300
	for range draws {
		chosen, err := GetRandomSatisfiedChannel("default", priorityTestModel, 0, nil, nil)
		require.NoError(t, err)
		require.NotNil(t, chosen, "an all-zero-weight tier must still select a channel")
		counts[chosen.Id]++
	}
	// Equal smoothing means every candidate keeps a share of the draw; a
	// degenerate picker hands every draw to one candidate and starves the
	// other two.
	for id, count := range counts {
		assert.Greater(t, count, draws/10,
			"channel %d must keep a share of the draw under the equal-weight smoothing", id)
	}
}

// TestGetChannel_DBPath_PriorityRetryStepsThroughAllTiers mirrors the tier
// stepping regression for the !MemoryCacheEnabled DB fallback path: the tried
// set drives the ladder there too. The two paths must stay in sync.
func TestGetChannel_DBPath_PriorityRetryStepsThroughAllTiers(t *testing.T) {
	truncateTables(t)
	withMemoryCache(t, false)
	seedPriorityChannels(t, [3]int{104001, 104002, 104003}, [3]int64{100, 50, 0}, [3]uint{10, 10, 10})

	// The highest tier was tried — must step to the next tier (priority=50).
	chosen, err := GetChannel("default", priorityTestModel, 0, nil, []int{104001})
	require.NoError(t, err)
	require.NotNil(t, chosen)
	assert.Equal(t, 104002, chosen.Id,
		"DB fallback: with the highest tier tried, the next attempt must land on priority=50")

	// The middle tier is still untried — retry=1 must NOT skip it.
	chosen, err = GetChannel("default", priorityTestModel, 1, nil, []int{104001})
	require.NoError(t, err)
	require.NotNil(t, chosen)
	assert.Equal(t, 104002, chosen.Id,
		"DB fallback: retry=1 with the middle tier untried must stay there — untried candidates beat the retry index")

	// The top two tiers are tried — the ladder reaches the bottom tier.
	chosen, err = GetChannel("default", priorityTestModel, 2, nil, []int{104001, 104002})
	require.NoError(t, err)
	require.NotNil(t, chosen)
	assert.Equal(t, 104003, chosen.Id,
		"DB fallback: with the top two tiers tried the ladder must reach priority=0")

	// All tiers hard-excluded must return nil.
	chosen, err = GetChannel("default", priorityTestModel, 0, nil, nil, 104001, 104002, 104003)
	require.NoError(t, err)
	assert.Nil(t, chosen, "DB fallback: excluding every candidate must return nil")
}

// TestGetChannel_DBPath_TriedSiblingsExhaustBeforeDescending mirrors the
// same-tier-exhaustion regression on the DB fallback path.
func TestGetChannel_DBPath_TriedSiblingsExhaustBeforeDescending(t *testing.T) {
	truncateTables(t)
	withMemoryCache(t, false)
	seedPriorityChannels(t, [3]int{108001, 108002, 108003}, [3]int64{100, 100, 0}, [3]uint{10, 10, 10})

	chosen, err := GetChannel("default", priorityTestModel, 1, nil, []int{108001})
	require.NoError(t, err)
	require.NotNil(t, chosen)
	assert.Equal(t, 108002, chosen.Id,
		"DB fallback: with one top-tier channel tried, the sibling must be picked before descending")

	chosen, err = GetChannel("default", priorityTestModel, 2, nil, []int{108001, 108002})
	require.NoError(t, err)
	require.NotNil(t, chosen)
	assert.Equal(t, 108003, chosen.Id,
		"DB fallback: with the whole top tier tried, the ladder must descend to the bottom tier")
}
