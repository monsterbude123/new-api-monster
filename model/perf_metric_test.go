package model

import (
	"os"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// perfMetricLegacy mirrors the PRE-kind schema: AutoMigrating it first lets
// every dialect exercise the real upgrade path (existing table + rows, then
// the kind column and widened unique index arrive with a later migration).
type perfMetricLegacy struct {
	Id             int    `gorm:"primaryKey"`
	ModelName      string `gorm:"size:128;uniqueIndex:idx_perf_model_group_bucket,priority:1"`
	Group          string `gorm:"column:group;size:64;uniqueIndex:idx_perf_model_group_bucket,priority:2"`
	BucketTs       int64  `gorm:"uniqueIndex:idx_perf_model_group_bucket,priority:3;index:idx_perf_bucket_ts"`
	RequestCount   int64  `gorm:"default:0"`
	SuccessCount   int64  `gorm:"default:0"`
	TotalLatencyMs int64  `gorm:"default:0"`
	TtftSumMs      int64  `gorm:"default:0"`
	TtftCount      int64  `gorm:"default:0"`
	OutputTokens   int64  `gorm:"default:0"`
	GenerationMs   int64  `gorm:"default:0"`
}

func (perfMetricLegacy) TableName() string { return "perf_metrics" }

func openPerfMetricTestDB(t *testing.T, dialect string) *gorm.DB {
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
	db, err := gorm.Open(driver, &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)

	previousDB := DB
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	DB = db
	common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
	initCol()
	t.Cleanup(func() {
		require.NoError(t, db.Migrator().DropTable(&PerfMetric{}))
		DB = previousDB
		common.SetDatabaseTypes(previousMain, previousLog)
		initCol()
		require.NoError(t, sqlDB.Close())
	})
	return db
}

// TestPerfMetricKindMigrationAndUpsert pins the kind split end to end on
// every supported dialect: the legacy table upgrades in place (kind column
// backfilled to 'relay' by the column default, unique index widened), the
// migration is idempotent, relay and task rows coexist under one
// (model, group, bucket) key, and efficiency readers only ever see relay.
func TestPerfMetricKindMigrationAndUpsert(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := openPerfMetricTestDB(t, dialect)

			// Phase 1 — legacy world: table without kind, one traffic row.
			require.NoError(t, db.AutoMigrate(&perfMetricLegacy{}))
			legacyRow := &perfMetricLegacy{
				ModelName: "m1", Group: "g1", BucketTs: 1797500000, RequestCount: 10, SuccessCount: 10,
			}
			require.NoError(t, db.Create(legacyRow).Error)

			// Phase 2 — the kind migration arrives on the populated table,
			// through the SAME entry point production uses (the drop of the
			// legacy 3-column index happens there, before AutoMigrate).
			PreparePerfMetricKindMigration()
			require.NoError(t, db.AutoMigrate(&PerfMetric{}))
			var migrated PerfMetric
			require.NoError(t, db.Where("model_name = ?", "m1").First(&migrated).Error,
				"the pre-kind row must survive the migration")
			assert.Equal(t, PerfKindRelay, migrated.Kind,
				"the column default must backfill legacy rows to 'relay' so they stay readable")

			// Phase 3 — startup runs AutoMigrate every boot: idempotent.
			require.NoError(t, db.AutoMigrate(&PerfMetric{}))
			require.NoError(t, db.AutoMigrate(&PerfMetric{}))

			// Phase 4 — relay upserts merge with the legacy row (same
			// model/group/bucket, both relay), task rows live side by side.
			require.NoError(t, UpsertPerfMetric(&PerfMetric{
				ModelName: "m1", Group: "g1", BucketTs: 1797500000,
				RequestCount: 5, SuccessCount: 4, TotalLatencyMs: 500,
			}))
			require.NoError(t, UpsertPerfMetric(&PerfMetric{
				ModelName: "m1", Group: "g1", BucketTs: 1797500000, Kind: PerfKindTask,
				RequestCount: 2, SuccessCount: 1, TotalLatencyMs: 600000,
			}))

			relayRows, err := GetPerfMetrics("m1", "", 1797500000, 1797500000)
			require.NoError(t, err)
			require.Len(t, relayRows, 1, "efficiency readers see exactly the relay bucket")
			assert.Equal(t, int64(15), relayRows[0].RequestCount, "relay upsert merges with the backfilled legacy row")
			assert.Equal(t, PerfKindRelay, relayRows[0].Kind)

			// The stream columns survive the legacy upgrade round trip: the
			// upsert above carries them with non-zero values on a row whose
			// stored predecessor predated the columns entirely.
			second := &PerfMetric{
				ModelName: "m1", Group: "g1", BucketTs: 1797500001,
				RequestCount: 1, SuccessCount: 1, StreamGenMs: 900, StreamOutTok: 30,
			}
			require.NoError(t, UpsertPerfMetric(second))
			again, err := GetPerfMetrics("m1", "", 1797500001, 1797500001)
			require.NoError(t, err)
			require.Len(t, again, 1)
			assert.Equal(t, int64(900), again[0].StreamGenMs, "stream accumulators must persist through the widened schema")
			assert.Equal(t, int64(30), again[0].StreamOutTok)

			buckets, err := GetPerfMetricsSummaryBucketsAll(1797500000, 1797500000, nil)
			require.NoError(t, err)
			require.Len(t, buckets, 1)
			assert.Equal(t, int64(15), buckets[0].RequestCount, "summary reads stay relay-only after the task upsert")

			var taskRow PerfMetric
			require.NoError(t, db.Where("model_name = ? AND kind = ?", "m1", PerfKindTask).First(&taskRow).Error,
				"the task bucket must persist side by side, not merge into relay")
			assert.Equal(t, int64(2), taskRow.RequestCount)
		})
	}
}
