package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The token-name filter must survive the two real-world gaps the field's
// snapshot semantics create: a renamed token must keep finding the rows
// written under its previous name (through token_id), and a stray space in
// the search box must not hide every row.

func TestLogTokenNameFilterFindsRenamedTokenRows(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := openLogStatTestDB(t, dialect)
			require.NoError(t, db.AutoMigrate(&Token{}))
			// The shared helper's cleanup drops only the logs table; keep the
			// token row out of the way both before and after, so a failed run
			// cannot poison the next one on the persistent test database.
			// Token soft-deletes, so the purge must be Unscoped to free the
			// primary key.
			require.NoError(t, db.Unscoped().Where("id = ?", 701).Delete(&Token{}).Error)
			t.Cleanup(func() {
				require.NoError(t, db.Unscoped().Where("id = ?", 701).Delete(&Token{}).Error)
			})

			token := Token{Id: 701, UserId: 1, Name: "old-name", Key: "sk-filter-test", Status: 1}
			require.NoError(t, db.Create(&token).Error)
			require.NoError(t, db.Model(&Token{}).Where("id = ?", 701).Update("name", "new-name").Error)

			seedLogStatRows(t, db, []Log{
				// Written before the rename: the row keeps the old name.
				{Type: LogTypeConsume, UserId: 1, TokenId: 701, TokenName: "old-name", Quota: 10,
					PromptTokens: 100, CompletionTokens: 0, Other: `{}`},
				// Written after the rename: the row carries the new name.
				{Type: LogTypeConsume, UserId: 1, TokenId: 701, TokenName: "new-name", Quota: 5,
					PromptTokens: 50, CompletionTokens: 0, Other: `{}`},
				// A different token entirely must never match.
				{Type: LogTypeConsume, UserId: 1, TokenId: 702, TokenName: "other-token", Quota: 99,
					PromptTokens: 999, CompletionTokens: 0, Other: `{}`},
			})

			logs, total, err := GetAllLogs(LogFilter{Type: LogTypeConsume, TokenName: "new-name"}, 0, 10)
			require.NoError(t, err)
			assert.Equal(t, int64(2), total, "the new name must find pre-rename rows through token_id")
			sum := 0
			for _, item := range logs {
				sum += item.Quota
			}
			assert.Equal(t, 15, sum, "the new name matches both the snapshot row and the new row")

			logs, total, err = GetAllLogs(LogFilter{Type: LogTypeConsume, TokenName: "old-name"}, 0, 10)
			require.NoError(t, err)
			assert.Equal(t, int64(1), total, "the old snapshot name must still find its own rows")

			// A stray space in the search box must not hide every row.
			_, total, err = GetAllLogs(LogFilter{Type: LogTypeConsume, TokenName: " new-name "}, 0, 10)
			require.NoError(t, err)
			assert.Equal(t, int64(2), total, "leading/trailing spaces are trimmed before matching")

			// The statistics bar runs the same semantics.
			stat, err := SumUsedQuota(LogTypeConsume, 0, 0, "", "", "new-name", 0, "")
			require.NoError(t, err)
			assert.Equal(t, 15, stat.Quota, "the stat endpoint matches the list endpoint")
		})
	}
}

// TestLogTokenNameFilterIsTheOnlyCondition pins the gorm root-handle trap:
// with type=0 (LogTypeUnknown, the UI's "all types") and no other filter, the
// token condition is the FIRST Where on the raw LOG_DB handle. gorm clones
// the handle on that call — dropping the returned instance silently dropped
// the whole condition, and the list returned every row unfiltered.
func TestLogTokenNameFilterIsTheOnlyCondition(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := openLogStatTestDB(t, dialect)
			require.NoError(t, db.AutoMigrate(&Token{}))
			require.NoError(t, db.Unscoped().Where("id = ?", 711).Delete(&Token{}).Error)
			t.Cleanup(func() {
				require.NoError(t, db.Unscoped().Where("id = ?", 711).Delete(&Token{}).Error)
			})

			token := Token{Id: 711, UserId: 1, Name: "solo-name", Key: "sk-solo-filter", Status: 1}
			require.NoError(t, db.Create(&token).Error)
			seedLogStatRows(t, db, []Log{
				{Type: LogTypeConsume, UserId: 1, TokenId: 711, TokenName: "solo-name", Quota: 3, Other: `{}`},
				{Type: LogTypeConsume, UserId: 1, TokenId: 712, TokenName: "other-name", Quota: 77, Other: `{}`},
			})

			// Type left at LogTypeUnknown on purpose: no earlier branch may
			// prime the gorm chain before the token condition.
			_, total, err := GetAllLogs(LogFilter{Type: LogTypeUnknown, TokenName: "solo-name"}, 0, 10)
			require.NoError(t, err)
			assert.Equal(t, int64(1), total,
				"a token-only filter on an unprimed chain must still restrict the rows")
		})
	}
}

// TestLogTokenNameFilterFuzzyContainsAndEscape pins the fuzzy semantics: a
// plain substring finds rows without any wildcard typing, and a % inside the
// search value stays a literal character (escaped) instead of widening the
// match to every row.
func TestLogTokenNameFilterFuzzyContainsAndEscape(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := openLogStatTestDB(t, dialect)
			require.NoError(t, db.AutoMigrate(&Token{}))
			require.NoError(t, db.Unscoped().Where("id IN (?)", []int{721, 722}).Delete(&Token{}).Error)
			t.Cleanup(func() {
				require.NoError(t, db.Unscoped().Where("id IN (?)", []int{721, 722}).Delete(&Token{}).Error)
			})

			for _, token := range []Token{
				{Id: 721, UserId: 1, Name: "融千度-张剑卿-测试", Key: "sk-fuzzy-a", Status: 1},
				{Id: 722, UserId: 1, Name: "100%压测专用", Key: "sk-fuzzy-b", Status: 1},
			} {
				require.NoError(t, db.Create(&token).Error)
			}
			seedLogStatRows(t, db, []Log{
				{Type: LogTypeConsume, UserId: 1, TokenId: 721, TokenName: "融千度-张剑卿-测试", Quota: 1, Other: `{}`},
				{Type: LogTypeConsume, UserId: 1, TokenId: 722, TokenName: "100%压测专用", Quota: 2, Other: `{}`},
				{Type: LogTypeConsume, UserId: 1, TokenId: 723, TokenName: "无关令牌", Quota: 99, Other: `{}`},
			})

			// A plain substring matches without typing any wildcard.
			logs, total, err := GetAllLogs(LogFilter{Type: LogTypeConsume, TokenName: "融千度"}, 0, 10)
			require.NoError(t, err)
			assert.Equal(t, int64(1), total, "a plain substring must find the token containing it")
			assert.Equal(t, 1, len(logs))

			// A % inside the value is a literal percent sign, not a wildcard:
			// it matches the 100% token only, never widens to every row.
			logs, total, err = GetAllLogs(LogFilter{Type: LogTypeConsume, TokenName: "100%"}, 0, 10)
			require.NoError(t, err)
			assert.Equal(t, int64(1), total,
				"a %% in the search value must stay literal instead of widening the match")
			assert.Equal(t, "100%压测专用", logs[0].TokenName)

			// The statistics bar runs the same fuzzy semantics.
			stat, err := SumUsedQuota(LogTypeConsume, 0, 0, "", "", "融千度", 0, "")
			require.NoError(t, err)
			assert.Equal(t, 1, stat.Quota)
		})
	}
}
