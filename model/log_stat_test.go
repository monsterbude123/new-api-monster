package model

import (
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// The log statistics aggregate reads the cache token counts out of the
// logs.other JSON blob, so every supported dialect must return the same
// numbers. The rate is the average per-minute rate over the selected range —
// a historical range must not report 0 just because it ended earlier than the
// last minute of wall-clock time.

func openLogStatTestDB(t *testing.T, dialect string) *gorm.DB {
	t.Helper()
	var driver gorm.Dialector
	switch dialect {
	case "sqlite":
		driver = sqlite.Open(":memory:")
	case "mysql":
		dsn := os.Getenv("TEST_MYSQL_DSN")
		if dsn == "" {
			t.Skip("TEST_MYSQL_DSN not configured")
		}
		driver = mysql.Open(dsn)
	case "postgres":
		dsn := os.Getenv("TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("TEST_POSTGRES_DSN not configured")
		}
		driver = postgres.Open(dsn)
	}
	// The statistics query addresses the logs table by its plain name, so the
	// test database must be dedicated to this test — a table prefix would
	// leave the query looking for a table that does not exist.
	db, err := gorm.Open(driver, &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)

	previousDB, previousLogDB := DB, LOG_DB
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	DB, LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
	initCol()
	t.Cleanup(func() {
		require.NoError(t, db.Migrator().DropTable(&Log{}))
		DB, LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMain, previousLog)
		initCol()
		require.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(&Log{}))
	return db
}

// seedLogStatRows writes one consume log per case: the rows carry the cache
// token counts inside the other JSON blob.
func seedLogStatRows(t *testing.T, db *gorm.DB, rows []Log) {
	t.Helper()
	for _, row := range rows {
		require.NoError(t, db.Create(&row).Error)
	}
}

func TestSumUsedQuotaRateAndCacheHitRate(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := openLogStatTestDB(t, dialect)

			// A window that ended long before "now": the rate must describe
			// the selected range, not the last minute of wall-clock time.
			windowEnd := time.Now().Add(-2 * time.Hour).Unix()
			windowStart := windowEnd - 60
			createdAt := windowStart + 10

			seedLogStatRows(t, db, []Log{
				{Type: LogTypeConsume, CreatedAt: createdAt, Quota: 10, PromptTokens: 100, CompletionTokens: 50,
					Other: `{"cache_tokens":900,"cache_creation_tokens":0}`},
				{Type: LogTypeConsume, CreatedAt: createdAt, Quota: 20, PromptTokens: 200, CompletionTokens: 100,
					Other: `{"cache_tokens":0,"cache_creation_tokens":300}`},
				{Type: LogTypeConsume, CreatedAt: createdAt, Quota: 5, PromptTokens: 0, CompletionTokens: 0,
					Other: `{}`},
				// An error log is not a consume log: it must not count.
				{Type: LogTypeError, CreatedAt: createdAt, Quota: 7, PromptTokens: 999, CompletionTokens: 999,
					Other: `{"cache_tokens":999}`},
			})

			stat, err := SumUsedQuota(LogTypeConsume, windowStart, windowEnd, "", "", "", 0, "")
			require.NoError(t, err)
			assert.Equal(t, 35, stat.Quota, "only consume logs count toward the quota")
			assert.InDelta(t, 3.0, stat.Rpm, 0.001, "the rate is the request count over the range's minutes")
			assert.InDelta(t, 450.0, stat.Tpm, 0.001, "the rate is the token total over the range's minutes")
			require.NotNil(t, stat.CacheHitRate)
			// 900 cache read tokens over 1500 input tokens (300 prompt + 900
			// cache read + 300 cache creation).
			assert.InDelta(t, 60.0, *stat.CacheHitRate, 0.01)

			// A ten-minute window with thirty requests reports three requests
			// per minute — the rate follows the window's length.
			for range 27 {
				seedLogStatRows(t, db, []Log{
					{Type: LogTypeConsume, CreatedAt: createdAt, Quota: 5, Other: `{}`},
				})
			}
			wideStat, err := SumUsedQuota(LogTypeConsume, windowStart-540, windowEnd, "", "", "", 0, "")
			require.NoError(t, err)
			assert.InDelta(t, 3.0, wideStat.Rpm, 0.001, "30 requests over 10 minutes are 3 requests per minute")
			assert.InDelta(t, 45.0, wideStat.Tpm, 0.001, "450 tokens over 10 minutes are 45 tokens per minute")
		})
	}
}

func TestSumUsedQuotaCacheHitRateWithoutInputTokens(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := openLogStatTestDB(t, dialect)

			windowEnd := time.Now().Add(-2 * time.Hour).Unix()
			windowStart := windowEnd - 60
			seedLogStatRows(t, db, []Log{
				{Type: LogTypeConsume, CreatedAt: windowStart + 10, Quota: 1, Other: `{}`},
				// A hand-edited row with an empty blob must not break the
				// aggregate: it counts as no cache token.
				{Type: LogTypeConsume, CreatedAt: windowStart + 10, Quota: 1, Other: ``},
			})

			stat, err := SumUsedQuota(LogTypeConsume, windowStart, windowEnd, "", "", "", 0, "")
			require.NoError(t, err)
			assert.InDelta(t, 2.0, stat.Rpm, 0.001)
			assert.Nil(t, stat.CacheHitRate, "a range without input tokens has no hit rate")
		})
	}
}

// TestSumUsedQuotaSurvivesMalformedOtherBlob pins the cross-dialect guard:
// every dialect's JSON accessor must treat a malformed blob and a
// non-numeric value as 0 instead of failing the whole aggregate query.
// PostgreSQL raises on ::jsonb for malformed text and on ::bigint for a
// non-numeric value, so it needs both guards; MySQL and SQLite need theirs.
func TestSumUsedQuotaSurvivesMalformedOtherBlob(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := openLogStatTestDB(t, dialect)

			windowEnd := time.Now().Add(-2 * time.Hour).Unix()
			windowStart := windowEnd - 60
			seedLogStatRows(t, db, []Log{
				{Type: LogTypeConsume, CreatedAt: windowStart + 10, Quota: 1, PromptTokens: 100, CompletionTokens: 0,
					Other: `not-json`},
				{Type: LogTypeConsume, CreatedAt: windowStart + 10, Quota: 1, PromptTokens: 100, CompletionTokens: 0,
					Other: `{"cache_tokens":"abc"}`},
				{Type: LogTypeConsume, CreatedAt: windowStart + 10, Quota: 1, PromptTokens: 100, CompletionTokens: 0,
					Other: `{"cache_tokens":50}`},
			})

			stat, err := SumUsedQuota(LogTypeConsume, windowStart, windowEnd, "", "", "", 0, "")
			require.NoError(t, err, "a malformed blob must not break the aggregate")
			assert.Equal(t, 3, stat.Quota)
			// Only the well-formed row contributes a cache token.
			require.NotNil(t, stat.CacheHitRate)
			assert.InDelta(t, 50.0/350.0*100, *stat.CacheHitRate, 0.01,
				"only the numeric cache token counts toward the hit rate")
		})
	}
}

// TestSumChannelModelThroughput pins the routing-health card's window
// aggregate: consume logs group per (channel, model), other log types and
// out-of-window rows stay out, and the channel filter narrows the scan.
func TestSumChannelModelThroughput(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := openLogStatTestDB(t, dialect)

			windowEnd := time.Now().Add(-2 * time.Hour).Unix()
			windowStart := windowEnd - 60
			inWindow := windowStart + 10
			seedLogStatRows(t, db, []Log{
				{Type: LogTypeConsume, CreatedAt: inWindow, ChannelId: 44, ModelName: "Qwen4-35B", PromptTokens: 100, CompletionTokens: 50},
				{Type: LogTypeConsume, CreatedAt: inWindow, ChannelId: 44, ModelName: "Qwen4-35B", PromptTokens: 100, CompletionTokens: 70},
				{Type: LogTypeConsume, CreatedAt: inWindow, ChannelId: 44, ModelName: "bge-m3", PromptTokens: 10, CompletionTokens: 0},
				{Type: LogTypeConsume, CreatedAt: inWindow, ChannelId: 37, ModelName: "Qwen4-35B", PromptTokens: 0, CompletionTokens: 900},
				// Out of window and non-consume rows must not count.
				{Type: LogTypeConsume, CreatedAt: windowStart - 1, ChannelId: 44, ModelName: "Qwen4-35B", CompletionTokens: 999},
				{Type: LogTypeError, CreatedAt: inWindow, ChannelId: 44, ModelName: "Qwen4-35B", CompletionTokens: 999},
			})

			rows, err := SumChannelModelThroughput(windowStart, windowEnd, nil)
			require.NoError(t, err)
			require.Len(t, rows, 3, "one row per surviving (channel, model) pair")
			byPair := make(map[string]ChannelModelThroughput, len(rows))
			for _, row := range rows {
				byPair[strconv.Itoa(row.ChannelID)+"|"+row.ModelName] = row
			}
			assert.Equal(t, int64(2), byPair["44|Qwen4-35B"].RequestCount)
			assert.Equal(t, int64(120), byPair["44|Qwen4-35B"].CompletionTokens)
			assert.Equal(t, int64(1), byPair["44|bge-m3"].RequestCount)
			assert.Equal(t, int64(0), byPair["44|bge-m3"].CompletionTokens)
			assert.Equal(t, int64(900), byPair["37|Qwen4-35B"].CompletionTokens)

			// The channel filter narrows the aggregate to those channels only.
			narrow, err := SumChannelModelThroughput(windowStart, windowEnd, []int{37})
			require.NoError(t, err)
			require.Len(t, narrow, 1)
			assert.Equal(t, 37, narrow[0].ChannelID)
			assert.Equal(t, int64(1), narrow[0].RequestCount)
			assert.Equal(t, int64(900), narrow[0].CompletionTokens)

			// Buckets fold the same rows into 30s cells aligned on the epoch;
			// both rows of pair (44, Qwen4-35B) share one bucket.
			buckets, err := SumChannelModelThroughputBuckets(windowStart, windowEnd, 30, []int{44})
			require.NoError(t, err)
			require.Len(t, buckets, 2, "one bucket per (channel, model) pair with traffic")
			bucketByKey := make(map[string]ChannelModelThroughputBucket, len(buckets))
			for _, b := range buckets {
				bucketByKey[strconv.Itoa(b.ChannelID)+"|"+b.ModelName] = b
			}
			qwen := bucketByKey["44|Qwen4-35B"]
			assert.Equal(t, int64(2), qwen.RequestCount)
			assert.Equal(t, int64(120), qwen.CompletionTokens)
			assert.Equal(t, 0, int(qwen.BucketStart%30), "bucket start aligns on the bucket width")
			m3 := bucketByKey["44|bge-m3"]
			assert.Equal(t, int64(1), m3.RequestCount)
		})
	}
}
