package model

import (
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PerfMetric stores aggregated relay performance metrics for the model square.
//
// Kind separates the two sampling domains that must never mix in one bucket:
// "relay" samples are per-request gateway efficiency (ms resolution), while
// "task" samples are async job durations (second resolution, minutes long) —
// mixing them turned the global average latency and tps into apples-and-
// oranges numbers. Efficiency readers (summary/model square) filter
// kind='relay'; task curves stay queryable for future UIs.
type PerfMetric struct {
	Id        int    `json:"id" gorm:"primaryKey"`
	ModelName string `json:"model_name" gorm:"size:128;uniqueIndex:idx_perf_model_group_bucket,priority:1"`
	Group     string `json:"group" gorm:"column:group;size:64;uniqueIndex:idx_perf_model_group_bucket,priority:2"`
	BucketTs  int64  `json:"bucket_ts" gorm:"uniqueIndex:idx_perf_model_group_bucket,priority:3;index:idx_perf_bucket_ts"`
	// Kind is part of the uniqueness: one (model, group, hour) can carry a
	// relay bucket AND a task bucket side by side. Legacy rows (added before
	// the column existed) are backfilled to 'relay' by the column default.
	Kind           string `json:"kind" gorm:"size:16;default:'relay';uniqueIndex:idx_perf_model_group_bucket,priority:4"`
	RequestCount   int64  `json:"-" gorm:"default:0"`
	SuccessCount   int64  `json:"-" gorm:"default:0"`
	TotalLatencyMs int64  `json:"-" gorm:"default:0"`
	TtftSumMs      int64  `json:"-" gorm:"default:0"`
	TtftCount      int64  `json:"-" gorm:"default:0"`
	// Streaming-only generation accumulators for the industry TPOT metric:
	// non-stream rows carry generationMs == total latency and would poison
	// a mixed average, so they are summed in their own columns.
	StreamGenMs  int64 `json:"-" gorm:"default:0"`
	StreamOutTok int64 `json:"-" gorm:"default:0"`
	OutputTokens int64 `json:"-" gorm:"default:0"`
	GenerationMs int64 `json:"-" gorm:"default:0"`
}

func (PerfMetric) TableName() string {
	return "perf_metrics"
}

// PreparePerfMetricKindMigration handles the one-time upgrade of the
// perf_metrics unique index when the kind column is introduced. GORM's
// migrator compares existing indexes by NAME and skips rebuilding them on
// some dialects (notably SQLite), so the legacy 3-column unique index
// (model, group, bucket) would silently survive and misdirect task-row
// upserts into relay-row accumulation. Dropping it BEFORE AutoMigrate lets
// the widened 4-column index (…, kind) be created; the guard keeps every
// later boot idempotent (nothing to drop once the column exists).
func PreparePerfMetricKindMigration() {
	if DB == nil || DB.Migrator().HasColumn(&PerfMetric{}, "kind") {
		return
	}
	if err := DB.Migrator().DropIndex(&PerfMetric{}, "idx_perf_model_group_bucket"); err != nil {
		// The legacy index may legitimately be absent (fresh install);
		// AutoMigrate creates the widened index either way.
		common.SysLog(common.LogText("perf_metrics kind migration: dropping legacy unique index skipped: %s", err.Error()))
	}
}

func UpsertPerfMetric(metric *PerfMetric) error {
	if metric == nil || metric.RequestCount == 0 {
		return nil
	}
	// Normalize before the INSERT: an empty kind would fall OUTSIDE the
	// kind='relay' read filter and make the row invisible to every reader.
	if metric.Kind == "" {
		metric.Kind = PerfKindRelay
	}
	return DB.Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "model_name"},
			{Name: "group"},
			{Name: "bucket_ts"},
			{Name: "kind"},
		},
		DoUpdates: clause.Assignments(map[string]any{
			"request_count":    gorm.Expr("perf_metrics.request_count + ?", metric.RequestCount),
			"success_count":    gorm.Expr("perf_metrics.success_count + ?", metric.SuccessCount),
			"total_latency_ms": gorm.Expr("perf_metrics.total_latency_ms + ?", metric.TotalLatencyMs),
			"ttft_sum_ms":      gorm.Expr("perf_metrics.ttft_sum_ms + ?", metric.TtftSumMs),
			"ttft_count":       gorm.Expr("perf_metrics.ttft_count + ?", metric.TtftCount),
			"stream_gen_ms":    gorm.Expr("perf_metrics.stream_gen_ms + ?", metric.StreamGenMs),
			"stream_out_tok":   gorm.Expr("perf_metrics.stream_out_tok + ?", metric.StreamOutTok),
			"output_tokens":    gorm.Expr("perf_metrics.output_tokens + ?", metric.OutputTokens),
			"generation_ms":    gorm.Expr("perf_metrics.generation_ms + ?", metric.GenerationMs),
		}),
	}).Create(metric).Error
}

func GetPerfMetrics(modelName string, group string, startTs int64, endTs int64) ([]PerfMetric, error) {
	var metrics []PerfMetric
	query := DB.Model(&PerfMetric{}).
		Where("model_name = ? AND kind = ? AND bucket_ts >= ? AND bucket_ts <= ?", modelName, PerfKindRelay, startTs, endTs)
	if group != "" {
		query = query.Where(commonGroupCol+" = ?", group)
	}
	err := query.Order("bucket_ts ASC").Find(&metrics).Error
	return metrics, err
}

type PerfMetricSummary struct {
	ModelName      string `json:"model_name"`
	RequestCount   int64  `json:"request_count"`
	SuccessCount   int64  `json:"success_count"`
	TotalLatencyMs int64  `json:"total_latency_ms"`
	OutputTokens   int64  `json:"output_tokens"`
	GenerationMs   int64  `json:"generation_ms"`
}

type PerfMetricSummaryBucket struct {
	ModelName      string `json:"model_name"`
	BucketTs       int64  `json:"bucket_ts"`
	RequestCount   int64  `json:"request_count"`
	SuccessCount   int64  `json:"success_count"`
	TotalLatencyMs int64  `json:"total_latency_ms"`
	TtftSumMs      int64  `json:"ttft_sum_ms"`
	TtftCount      int64  `json:"ttft_count"`
	StreamGenMs    int64  `json:"stream_gen_ms"`
	StreamOutTok   int64  `json:"stream_out_tok"`
	OutputTokens   int64  `json:"output_tokens"`
	GenerationMs   int64  `json:"generation_ms"`
}

func GetPerfMetricsSummaryAll(startTs int64, endTs int64, groups []string) ([]PerfMetricSummary, error) {
	var summaries []PerfMetricSummary
	query := DB.Model(&PerfMetric{}).
		Select("model_name, SUM(request_count) as request_count, SUM(success_count) as success_count, SUM(total_latency_ms) as total_latency_ms, SUM(output_tokens) as output_tokens, SUM(generation_ms) as generation_ms").
		Where("bucket_ts >= ? AND bucket_ts <= ?", startTs, endTs)
	if groups != nil {
		if len(groups) == 0 {
			return summaries, nil
		}
		query = query.Where(commonGroupCol+" IN ?", groups)
	}
	err := query.
		Group("model_name").
		Having("SUM(request_count) > 0").
		Find(&summaries).Error
	return summaries, err
}

// PerfKindRelay / PerfKindTask separate per-request gateway efficiency
// samples from async job duration samples; efficiency readers filter relay.
const (
	PerfKindRelay = "relay"
	PerfKindTask  = "task"
)

func GetPerfMetricsSummaryBucketsAll(startTs int64, endTs int64, groups []string) ([]PerfMetricSummaryBucket, error) {
	var summaries []PerfMetricSummaryBucket
	query := DB.Model(&PerfMetric{}).
		Select("model_name, bucket_ts, SUM(request_count) as request_count, SUM(success_count) as success_count, SUM(total_latency_ms) as total_latency_ms, SUM(ttft_sum_ms) as ttft_sum_ms, SUM(ttft_count) as ttft_count, SUM(stream_gen_ms) as stream_gen_ms, SUM(stream_out_tok) as stream_out_tok, SUM(output_tokens) as output_tokens, SUM(generation_ms) as generation_ms").
		Where("kind = ? AND bucket_ts >= ? AND bucket_ts <= ?", PerfKindRelay, startTs, endTs)
	if groups != nil {
		if len(groups) == 0 {
			return summaries, nil
		}
		query = query.Where(commonGroupCol+" IN ?", groups)
	}
	err := query.
		Group("model_name, bucket_ts").
		Having("SUM(request_count) > 0").
		Order("bucket_ts ASC").
		Find(&summaries).Error
	return summaries, err
}

// GetRecentPerfMetricSuccessBuckets reads the latest nonempty hours within
// the supplied history window, independently of the summary's reporting window.
func GetRecentPerfMetricSuccessBuckets(modelName string, startTs int64, endTs int64, groups []string, limit int) ([]PerfMetricSummaryBucket, error) {
	if modelName == "" || limit <= 0 || (groups != nil && len(groups) == 0) {
		return nil, nil
	}
	const hourBucket = "bucket_ts - (bucket_ts % 3600)"
	query := DB.Model(&PerfMetric{}).
		Select("model_name, "+hourBucket+" AS bucket_ts, SUM(request_count) AS request_count, SUM(success_count) AS success_count").
		Where("model_name = ? AND kind = ? AND bucket_ts >= ? AND bucket_ts <= ? AND request_count > 0", modelName, PerfKindRelay, startTs, endTs)
	if groups != nil {
		query = query.Where(commonGroupCol+" IN ?", groups)
	}
	var buckets []PerfMetricSummaryBucket
	err := query.Group("model_name, " + hourBucket).
		Order("bucket_ts DESC").Limit(limit).Find(&buckets).Error
	return buckets, err
}

func DeletePerfMetricsBefore(cutoffTs int64) error {
	if cutoffTs <= 0 {
		return nil
	}
	return DB.Where("bucket_ts < ?", cutoffTs).Delete(&PerfMetric{}).Error
}

func PerfMetricStartTime(hours int) int64 {
	if hours <= 0 {
		hours = 24
	}
	return time.Now().Add(-time.Duration(hours) * time.Hour).Unix()
}
