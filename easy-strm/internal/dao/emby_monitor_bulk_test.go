package dao

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/pgtest"

	"github.com/DATA-DOG/go-sqlmock"
)

var embyMonitorNoStoredRows = []string{"item_id", "item_type", "name", "series_name", "production_year", "image_tag", "date_created"}

type embyMonitorBatchArgument struct{ size int }

func (argument embyMonitorBatchArgument) Match(value driver.Value) bool {
	raw, ok := value.(string)
	if !ok {
		return false
	}
	var items []domain.EmbyMonitorItem
	if json.Unmarshal([]byte(raw), &items) != nil || len(items) != argument.size {
		return false
	}
	for _, item := range items {
		if item.ItemID == "0" && item.Name != "latest" {
			return false
		}
	}
	return true
}

func TestEmbyMonitorItemsChunkedAtomicAndLastDuplicateWins(t *testing.T) {
	for _, failure := range []int{-1, 0, 1, 2} {
		t.Run(fmt.Sprint(failure), func(t *testing.T) {
			database, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
			if err != nil {
				t.Fatal(err)
			}
			defer database.Close()
			now := time.Now()
			items := make([]domain.EmbyMonitorItem, 0, 1201)
			for index := 0; index < 1200; index++ {
				items = append(items, domain.EmbyMonitorItem{ItemID: fmt.Sprint(index), Name: "original", DateCreated: now})
			}
			items = append(items, domain.EmbyMonitorItem{ItemID: "0", Name: "latest", DateCreated: now})
			failureErr := errors.New("chunk failed")
			mock.ExpectBegin()
			mock.ExpectQuery(embyMonitorExistingSQL).WithArgs(3).WillReturnRows(sqlmock.NewRows(embyMonitorNoStoredRows))
			for index, size := range []int{500, 500, 200} {
				expect := mock.ExpectExec(embyMonitorUpsertSQL).WithArgs(embyMonitorBatchArgument{size}, 3, now, true)
				if index == failure {
					expect.WillReturnError(failureErr)
					break
				}
				expect.WillReturnResult(sqlmock.NewResult(0, int64(size)))
			}
			if failure < 0 {
				mock.ExpectCommit()
			} else {
				mock.ExpectRollback()
			}
			err = NewEmbyMonitorDAO(database).UpsertItems(3, items, true, now)
			if (failure < 0 && err != nil) || (failure >= 0 && !errors.Is(err, failureErr)) {
				t.Fatal(err)
			}
			if err = mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestEmbyMonitorUpsertItemsSQLAndParameters(t *testing.T) {
	for _, baseline := range []bool{false, true} {
		t.Run(fmt.Sprint(baseline), func(t *testing.T) {
			database, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
			if err != nil {
				t.Fatal(err)
			}
			defer database.Close()
			now := time.Date(2026, 10, 17, 0, 0, 0, 0, time.UTC)
			item := domain.EmbyMonitorItem{ItemID: "item", ItemType: "Episode", Name: "名称", SeriesName: "剧集", Year: 2024, ImageTag: "image", DateCreated: now.Add(-time.Hour)}
			payload, err := json.Marshal([]domain.EmbyMonitorItem{item})
			if err != nil {
				t.Fatal(err)
			}
			mock.ExpectBegin()
			mock.ExpectQuery(embyMonitorExistingSQL).WithArgs(3).WillReturnRows(sqlmock.NewRows(embyMonitorNoStoredRows))
			mock.ExpectExec(embyMonitorUpsertSQL).WithArgs(string(payload), 3, now, baseline).WillReturnResult(sqlmock.NewResult(0, 0))
			mock.ExpectCommit()
			if err := NewEmbyMonitorDAO(database).UpsertItems(3, []domain.EmbyMonitorItem{item}, baseline, now); err != nil {
				t.Fatal(err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestEmbyMonitorUpsertItemsEmptyAndTransactionFailures(t *testing.T) {
	for _, phase := range []string{"empty", "begin", "query", "commit"} {
		t.Run(phase, func(t *testing.T) {
			database, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
			if err != nil {
				t.Fatal(err)
			}
			defer database.Close()
			var items []domain.EmbyMonitorItem
			var expectedErr error
			now := time.Now()
			if phase != "empty" {
				items = []domain.EmbyMonitorItem{{ItemID: "item", DateCreated: now}}
				expectedErr = errors.New("事务故障: " + phase)
				switch phase {
				case "begin":
					mock.ExpectBegin().WillReturnError(expectedErr)
				case "query":
					mock.ExpectBegin()
					mock.ExpectQuery(embyMonitorExistingSQL).WithArgs(3).WillReturnError(expectedErr)
					mock.ExpectRollback()
				default:
					mock.ExpectBegin()
					mock.ExpectQuery(embyMonitorExistingSQL).WithArgs(3).WillReturnRows(sqlmock.NewRows(embyMonitorNoStoredRows))
					mock.ExpectExec(embyMonitorUpsertSQL).WithArgs(embyMonitorBatchArgument{1}, 3, now, false).WillReturnResult(sqlmock.NewResult(0, 1))
					mock.ExpectCommit().WillReturnError(expectedErr)
				}
			}
			if err := NewEmbyMonitorDAO(database).UpsertItems(3, items, false, now); !errors.Is(err, expectedErr) {
				t.Fatalf("事务错误丢失: %v", err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// embyMonitorPayloadIDs 校验批量 upsert 载荷恰好是期望的条目 ID（按顺序）。
type embyMonitorPayloadIDs []string

func (expected embyMonitorPayloadIDs) Match(value driver.Value) bool {
	raw, ok := value.(string)
	if !ok {
		return false
	}
	var items []domain.EmbyMonitorItem
	if json.Unmarshal([]byte(raw), &items) != nil || len(items) != len(expected) {
		return false
	}
	for index, item := range items {
		if item.ItemID != expected[index] {
			return false
		}
	}
	return true
}

// TestEmbyMonitorUpsertItemsSkipsUnchanged 已入库且字段完全一致的条目不再进入 upsert；
// 新条目、任一字段变化、以及无法在 Go 侧确定微秒舍入的条目仍交给数据库判断。
func TestEmbyMonitorUpsertItemsSkipsUnchanged(t *testing.T) {
	database, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	now := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	created := time.Date(2024, 1, 2, 3, 4, 5, 123456700, time.UTC)                                         // Emby 7 位小数，PG 存为 .123457
	storedCreated := time.Date(2024, 1, 2, 3, 4, 5, 123457000, time.UTC).In(time.FixedZone("CST", 8*3600)) // 同一时刻、不同时区
	half := time.Date(2024, 1, 2, 3, 4, 5, 123456500, time.UTC)
	base := domain.EmbyMonitorItem{ItemType: "Movie", Name: "电影", SeriesName: "", Year: 2024, ImageTag: "tag", DateCreated: created}
	with := func(id string, change func(*domain.EmbyMonitorItem)) domain.EmbyMonitorItem {
		item := base
		item.ItemID = id
		if change != nil {
			change(&item)
		}
		return item
	}
	items := []domain.EmbyMonitorItem{
		with("a-same", nil),
		with("b-new", nil),
		with("c-name", func(item *domain.EmbyMonitorItem) { item.Name = "新名称" }),
		with("d-type", func(item *domain.EmbyMonitorItem) { item.ItemType = "Series" }),
		with("e-series", func(item *domain.EmbyMonitorItem) { item.SeriesName = "剧" }),
		with("f-year", func(item *domain.EmbyMonitorItem) { item.Year = 2023 }),
		with("g-image", func(item *domain.EmbyMonitorItem) { item.ImageTag = "other" }),
		with("h-date", func(item *domain.EmbyMonitorItem) { item.DateCreated = created.Add(time.Second) }),
		with("i-half", func(item *domain.EmbyMonitorItem) { item.DateCreated = half }),
		with("j-same", nil),
	}
	rows := sqlmock.NewRows(embyMonitorNoStoredRows)
	for _, id := range []string{"a-same", "c-name", "d-type", "e-series", "f-year", "g-image", "h-date", "j-same"} {
		rows.AddRow(id, "Movie", "电影", "", 2024, "tag", storedCreated)
	}
	rows.AddRow("i-half", "Movie", "电影", "", 2024, "tag", half.Round(time.Microsecond))
	rows.AddRow("z-stale", "Movie", "已从 Emby 删除", "", 2000, "", storedCreated) // 本轮未出现的旧行只读不写
	mock.ExpectBegin()
	mock.ExpectQuery(embyMonitorExistingSQL).WithArgs(3).WillReturnRows(rows)
	mock.ExpectExec(embyMonitorUpsertSQL).
		WithArgs(embyMonitorPayloadIDs{"b-new", "c-name", "d-type", "e-series", "f-year", "g-image", "h-date", "i-half"}, 3, now, false).
		WillReturnResult(sqlmock.NewResult(0, 8))
	mock.ExpectCommit()
	if err := NewEmbyMonitorDAO(database).UpsertItems(3, items, false, now); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// TestEmbyMonitorUpsertItemsAllUnchangedSkipsWrite 全部未变化时只读一次、不执行任何 upsert。
func TestEmbyMonitorUpsertItemsAllUnchangedSkipsWrite(t *testing.T) {
	database, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	now := time.Now()
	created := time.Date(2025, 5, 6, 7, 8, 9, 0, time.UTC)
	items := make([]domain.EmbyMonitorItem, 0, 1200)
	rows := sqlmock.NewRows(embyMonitorNoStoredRows)
	for index := 0; index < 1200; index++ {
		id := fmt.Sprint(index)
		items = append(items, domain.EmbyMonitorItem{ItemID: id, ItemType: "Series", Name: "名" + id, Year: 2020, DateCreated: created})
		rows.AddRow(id, "Series", "名"+id, "", 2020, "", created)
	}
	mock.ExpectBegin()
	mock.ExpectQuery(embyMonitorExistingSQL).WithArgs(3).WillReturnRows(rows)
	mock.ExpectCommit()
	if err := NewEmbyMonitorDAO(database).UpsertItems(3, items, true, now); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// TestPostgresMicrosecondTime 微秒舍入与 PG 一致，半微秒交给数据库判断。
func TestPostgresMicrosecondTime(t *testing.T) {
	base := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		nanos int
		want  int
		ok    bool
	}{{0, 0, true}, {1000, 1000, true}, {1400, 1000, true}, {1600, 2000, true}, {123456700, 123457000, true}, {1500, 0, false}}
	for _, c := range cases {
		got, ok := postgresMicrosecondTime(base.Add(time.Duration(c.nanos)))
		if ok != c.ok || (ok && !got.Equal(base.Add(time.Duration(c.want)))) {
			t.Fatalf("nanos=%d got=%v ok=%v", c.nanos, got, ok)
		}
	}
}

// TestEmbyMonitorUpsertItemsPostgres 在真实 PostgreSQL 上校验跳过未变化条目后的写入语义：
// 新条目记录本轮 first_seen_at/is_baseline，变化条目只更新展示字段，未变化条目（含 7 位小数时间）不产生新行版本。
func TestEmbyMonitorUpsertItemsPostgres(t *testing.T) {
	database := pgtest.Start(t)
	if _, err := database.Exec(`INSERT INTO t_emby_server(id,name,base_url) VALUES(7,'测试','http://emby')`); err != nil {
		t.Fatal(err)
	}
	monitor := NewEmbyMonitorDAO(database)
	first := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	created := time.Date(2024, 1, 2, 3, 4, 5, 123456700, time.UTC)
	items := []domain.EmbyMonitorItem{
		{ItemID: "same", ItemType: "Movie", Name: "不变", Year: 2024, ImageTag: "tag", DateCreated: created},
		{ItemID: "renamed", ItemType: "Series", Name: "旧名", DateCreated: created},
		{ItemID: "half", ItemType: "Movie", Name: "半微秒", DateCreated: created.Truncate(time.Microsecond).Add(500)},
	}
	if err := monitor.UpsertItems(7, items, true, first); err != nil {
		t.Fatal(err)
	}
	type row struct {
		name      string
		firstSeen time.Time
		baseline  bool
		xmin      string
	}
	read := func() map[string]row {
		rows, err := database.Query(`SELECT item_id,name,first_seen_at,is_baseline,xmin::text FROM t_emby_monitor_item WHERE server_id=7`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		result := map[string]row{}
		for rows.Next() {
			var id string
			var r row
			if err := rows.Scan(&id, &r.name, &r.firstSeen, &r.baseline, &r.xmin); err != nil {
				t.Fatal(err)
			}
			result[id] = r
		}
		return result
	}
	before := read()
	second := first.Add(5 * time.Minute)
	items[1].Name = "新名"
	items = append(items, domain.EmbyMonitorItem{ItemID: "fresh", ItemType: "Movie", Name: "新入库", DateCreated: second})
	if err := monitor.UpsertItems(7, items, false, second); err != nil {
		t.Fatal(err)
	}
	after := read()
	if after["same"] != before["same"] {
		t.Fatalf("未变化条目不应被重写: %+v -> %+v", before["same"], after["same"])
	}
	if after["half"] != before["half"] {
		t.Fatalf("半微秒条目交给数据库判断后也不应被重写: %+v -> %+v", before["half"], after["half"])
	}
	renamed := after["renamed"]
	if renamed.name != "新名" || !renamed.firstSeen.Equal(first) || !renamed.baseline {
		t.Fatalf("变化条目只应更新展示字段: %+v", renamed)
	}
	fresh := after["fresh"]
	if !fresh.firstSeen.Equal(second) || fresh.baseline {
		t.Fatalf("新条目应记录本轮发现时间且非基线: %+v", fresh)
	}
}
