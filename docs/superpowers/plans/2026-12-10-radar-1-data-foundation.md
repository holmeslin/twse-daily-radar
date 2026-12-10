# 盤前雷達第一段：資料基礎 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 讓盤前雷達能拿到 2026-12-08 之後每一天、每一檔上市股的日 K、還原收盤價、成交金額與融券餘額，並知道每個來源最後一次成功是什麼時候、哪些日子缺了。

**Architecture:** 新增 `internal/calendar`（休市日與交易日）、`internal/daily`（從每日快照組出逐日資料、偵測公司行動、和 FinMind 歷史銜接）。`internal/official` 加上各快照端點的解析器，`internal/rawstore` 加上版本挑選與來源狀態檔，`cmd/snapshot` 每次執行寫來源狀態。這一段不產生頁面，第二段的 `cmd/radar` 只透過 `daily.Load` 取資料。

**Tech Stack:** Go（版本見 `go.mod`）、`github.com/shopspring/decimal`、標準函式庫。不新增相依套件。

**Spec:** `docs/superpowers/specs/2026-12-10-premarket-radar-design.md`（〈實作順序〉第 1 段、〈來源狀態與資料日期〉、〈12-08 之後的日 K 與還原價〉、〈缺日的容忍度〉）

## Global Constraints

- 測試資料一律手寫，代號用 `9001`～`9099` 這類虛構代號，數值虛構。不得把 `raw/` 裡的任何數值寫進測試、註解、commit 或 PR（見 `docs/learning/phase1.md` 與專案慣例）。
- 程式碼註解、commit 訊息、PR 內文用繁體中文，依臺灣用語，全形標點；識別字保留英文。
- 金額與價格一律用 `decimal.Decimal`，不經過 `float64`。
- 交易日：週一到週五，扣掉 `holidays.txt` 列出的休市日。
- 無日期來源：TWT84U 用 `LastTradingDay` 加休市日推定；MI_MARGN 用「前日餘額等於上一版今日餘額」串接；TWT85U 以最後成功擷取時間為準。
- 公司行動偵測：參考價（TWT84U `TodayOpeningRefPrice`，沒有時用「收盤 − 漲跌」）與前一日收盤相差至少一個 tick，就是公司行動；一律用隱含比例 `前一日收盤 ÷ 參考價` 還原。
- 缺日容忍：取最大值或平均值的窗，有效天數不得少於窗長的 95%（這一段只提供缺日清單與逐日資料，窗的計算在第二、三段）。
- 解析錯誤訊息只寫代號與欄位名稱，不寫欄位值，讓之後公開 log 的處理更單純。
- 每個 commit 前跑 `gofmt -l . && go vet ./... && go test ./...`，全部乾淨。

## Review Focus

1. STOCK_DAY_ALL 裡沒有成交的股票，價格欄是 `--` 或空字串：要解析成零價格列，不能讓整份回應解析失敗。測試放在 Task 4。
2. 同一個交易日被抓到兩個不同版本（例如交易所事後更正）：只取最後一個版本，不產生兩筆同日資料。測試放在 Task 6。
3. TWT84U 的某一版推定出的日子，對不上任何一份 STOCK_DAY_ALL 的日子（例如更新前抓到的舊表）：不能被硬配到別的日子。測試放在 Task 6。
4. 連假或颱風停市後的第一個交易日：不能把休市日算成缺日；`holidays.txt` 沒有當年度資料時 `HasYear` 回傳 false。測試放在 Task 1 與 Task 6。
5. MI_MARGN 這一晚內容沒變（沒有新版本），但 STOCK_DAY_ALL 有新的一天：那一天的融券要標成缺漏，不能沿用前一天的餘額。測試放在 Task 6。

---

### Task 1: 休市日與交易日（`internal/calendar`）

**Files:**
- Create: `internal/calendar/calendar.go`
- Test: `internal/calendar/calendar_test.go`
- Modify: `internal/official/official.go`（`ExRights` 推算今天改用休市日）、`internal/official/official_test.go`、`cmd/forward/main.go`（新增 `-holidays` 旗標，預設 `raw/holidays.txt`）

**Interfaces:**
- Produces:
  - `type Holidays struct{ ... }`（內部是 `map[time.Time]bool` 與已出現的年份）
  - `func Parse(r io.Reader) (Holidays, error)`：每行一個 `YYYY-MM-DD`，`#` 開頭與空行忽略，格式錯誤回傳含行號的錯誤
  - `func Load(path string) (Holidays, error)`：檔案不存在回傳空的 `Holidays`、不報錯
  - `func (h Holidays) IsTradingDay(d time.Time) bool`
  - `func (h Holidays) Next(d time.Time) time.Time`：d 之後（不含 d）的第一個交易日
  - `func (h Holidays) Prev(d time.Time) time.Time`：d 之前（不含 d）的最後一個交易日
  - `func (h Holidays) HasYear(y int) bool`：檔案裡有任何一天屬於 y 年
  - `func (h Holidays) Between(from, to time.Time) []time.Time`：含頭含尾的所有交易日
  - `official.ExRights(notice, limitsTable []byte, h calendar.Holidays) ([]ExRight, error)`：簽名加上 `h`，「今天」改成 `h.Next(最新的 LastTradingDay)`，並刪掉原本的 `shortcut:` 註解

- [ ] **Step 1: 寫失敗的測試**

```go
func TestTradingDays(t *testing.T) {
	h, err := Parse(strings.NewReader("# 虛構休市日\n2026-12-25\n\n2027-01-01\n"))
	// IsTradingDay(2026-12-25 週五) == false；IsTradingDay(2026-12-26 週六) == false
	// Next(2026-12-24) == 2026-12-28；Prev(2026-12-28) == 2026-12-24
	// HasYear(2026) && HasYear(2027) && !HasYear(2028)
	// len(Between(2026-12-21, 2026-12-31)) == 8
}
func TestParseRejectsBadLine(t *testing.T)   // "2026-13-01" 回傳錯誤，訊息含「第 1 行」
func TestLoadMissingFileIsEmpty(t *testing.T) // Load(不存在的路徑) 無錯誤、HasYear(2026) == false
```

`official_test.go` 新增：`TestExRightsSkipsHoliday`：LastTradingDay 是 115/12/24（四），休市日含 2026-12-25，預告表那筆在 1151228，要對到 2026-12-28；既有測試改成傳入空的 `Holidays`。

- [ ] **Step 2: 跑測試確認失敗**

Run: `go test ./internal/calendar ./internal/official`
Expected: FAIL（`Parse` 未定義、`ExRights` 參數數量不符）

- [ ] **Step 3: 實作 `calendar` 與修改 `ExRights`、`cmd/forward`**

- [ ] **Step 4: 跑測試確認通過**

Run: `go test ./...`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/calendar internal/official cmd/forward
git commit -m "feat: 休市日與交易日（internal/calendar），前向對帳推算日期改用休市日"
```

---

### Task 2: 依時間挑版本（`internal/rawstore`）

**Files:**
- Modify: `internal/rawstore/rawstore.go`
- Test: `internal/rawstore/rawstore_test.go`
- Modify: `cmd/forward/main.go`（改用 `AsOf`，行為不變）

**Interfaces:**
- Produces:
  - `func Versions(manifest, source string) ([]Entry, error)`：該來源的所有清單行，依 `FirstSeen` 由舊到新
  - `func AsOf(vs []Entry, t time.Time) (Entry, bool)`：`FirstSeen` 不晚於 t 的最後一版
  - `const SameRun = 10 * time.Minute`（從 `cmd/forward` 搬來：同一次快照的各來源相隔不超過這個時間）

- [ ] **Step 1: 寫失敗的測試**

```go
func TestAsOf(t *testing.T) {
	// 三個版本 FirstSeen 依序 10:00、12:00、14:00（虛構 sha）
	// AsOf(vs, 09:59) 回傳 false
	// AsOf(vs, 12:00).SHA256 == 第二版；AsOf(vs, 13:59).SHA256 == 第二版
}
func TestVersionsFiltersAndSorts(t *testing.T) // 清單裡兩個來源、順序打亂，只回傳指定來源且由舊到新
```

- [ ] **Step 2: 跑測試確認失敗**

Run: `go test ./internal/rawstore`
Expected: FAIL（`AsOf` 未定義）

- [ ] **Step 3: 實作，並把 `cmd/forward` 內的迴圈換成 `AsOf(notices, t.FirstSeen.Add(rawstore.SameRun))`**

- [ ] **Step 4: 跑測試確認通過，並在本機用私有庫重跑一次 `go run ./cmd/forward -official-manifest <data 分支的清單>`，結果和改動前一致**

Run: `go test ./... && go run ./cmd/forward -official-manifest /tmp/manifest.jsonl`（清單用 `git show origin/data:data/manifest.jsonl` 取出）
Expected: PASS，前向對帳的吻合與不符筆數和改動前相同

- [ ] **Step 5: Commit**

```bash
git add internal/rawstore cmd/forward
git commit -m "refactor: 依時間挑版本的 rawstore.Versions 與 AsOf，前向對帳改用它"
```

---

### Task 3: 每個來源的最後成功時間（`cmd/snapshot`）

**Files:**
- Create: `internal/rawstore/status.go`
- Test: `internal/rawstore/status_test.go`
- Modify: `cmd/snapshot/main.go`（新增 `-status` 旗標，預設 `raw/status/sources.json`；dry-run 不寫）、`.github/workflows/snapshot.yml`（傳入 `-status raw/status/sources.json`）

**Interfaces:**
- Produces:
  - `type SourceStatus struct { LastAttempt, LastSuccess, LastChange time.Time; LastError string }`（JSON 欄位 `last_attempt`、`last_success`、`last_change`、`last_error`）
  - `func ReadStatus(path string) (map[string]SourceStatus, error)`：檔案不存在回傳空 map
  - `func UpdateStatus(path, source string, at time.Time, ok, changed bool, errMsg string) error`：讀、改一個來源、寫回；成功時清空 `LastError`；失敗時只更新 `LastAttempt` 與 `LastError`；先寫暫存檔再改名
- `cmd/snapshot`：每個來源重試結束後呼叫一次 `UpdateStatus`，`changed` 取 `rawstore.Put` 回傳的 `isNew`。`errMsg` 用現有的錯誤字串（它只含狀態碼、大小、雜湊，不含回應內容）。

- [ ] **Step 1: 寫失敗的測試**

```go
func TestUpdateStatus(t *testing.T) {
	// 第一次：成功且有變 → LastSuccess == LastChange == at1
	// 第二次：成功但沒變 → LastSuccess == at2、LastChange 仍是 at1
	// 第三次：失敗 → LastAttempt == at3、LastSuccess 仍是 at2、LastError == "timeout"
	// 另一個來源的紀錄不受影響
}
func TestReadStatusMissingFile(t *testing.T) // 不存在 → 空 map、無錯誤
```

- [ ] **Step 2: 跑測試確認失敗**

Run: `go test ./internal/rawstore`
Expected: FAIL（`UpdateStatus` 未定義）

- [ ] **Step 3: 實作 `status.go`，接進 `cmd/snapshot` 與 workflow**

- [ ] **Step 4: 跑測試確認通過**

Run: `go test ./... && go vet ./cmd/snapshot`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/rawstore cmd/snapshot .github/workflows/snapshot.yml
git commit -m "feat: snapshot 每次執行記錄各來源最後成功、最後變動與最後錯誤（私有庫 status/sources.json）"
```

---

### Task 4: 快照端點解析器（`internal/official`）

**Files:**
- Create: `internal/official/daily.go`
- Test: `internal/official/daily_test.go`

欄位名稱取自官方 swagger（`https://openapi.twse.com.tw/v1/swagger.json`）。日期格式與數字格式（千分位逗號、正負號、`--`）以私有庫的實際回應確認，但測試只用手寫的虛構回應。

**Interfaces:**
- Consumes: `calendar.Holidays`（Task 1）
- Produces:
  - `type DayRow struct { Code string; Open, High, Low, Close, Change decimal.Decimal; Volume, Value int64 }`
  - `func ParseStockDayAll(body []byte) (time.Time, []DayRow, error)`：欄位 `Date`（民國年）、`Code`、`TradeVolume`、`TradeValue`、`OpeningPrice`、`HighestPrice`、`LowestPrice`、`ClosingPrice`、`Change`；沒有成交的價格欄（`--`、空字串）解析成零；整份回應的 `Date` 不一致時回傳錯誤
  - `type LimitRow struct { Code string; Up, Down, Ref, PrevClose decimal.Decimal }`
  - `func ParseLimits(body []byte, h calendar.Holidays) (time.Time, []LimitRow, error)`：欄位 `TodayLimitUp`、`TodayLimitDown`、`TodayOpeningRefPrice`、`PreviousDayPrice`、`LastTradingDay`；日期是 `h.Next(最新的 LastTradingDay)`。`ExRights` 改成呼叫它，不再自己推日期
  - `type MarginRow struct { Code string; ShortPrev, ShortToday int64 }`
  - `func ParseMargin(body []byte) ([]MarginRow, error)`：欄位 `股票代號`、`融券前日餘額`、`融券今日餘額`
  - `type Halt struct { Code string; From, Until time.Time }`（`Until` 為零表示未定恢復日）
  - `func ParseHalts(body []byte) ([]Halt, error)`：欄位 `Code`、`TradingHaltDate`、`TradingResumptionDate`
  - `type Disposal struct { Code string; From, To time.Time }`
  - `func ParsePunish(body []byte) ([]Disposal, error)`：欄位 `Code`、`DispositionPeriod`（起迄兩個日期）
  - `func ParseAltered(body []byte) ([]string, error)`：TWT85U 的 `Code` 清單

- [ ] **Step 1: 寫失敗的測試**

```go
func TestParseStockDayAll(t *testing.T) {
	// 虛構回應三列：9001 正常、9002 沒有成交（價格欄 "--"）、9003 成交股數含千分位 "1,234,000"
	// 回傳日期 == 2026-12-09（Date "1151209"）
	// 9002 的 Close.IsZero()；9003 的 Volume == 1234000；9001 的 Change 為負時保留負號
}
func TestParseStockDayAllMixedDates(t *testing.T) // 兩列 Date 不同 → 錯誤
func TestParseLimitsInfersDay(t *testing.T)       // LastTradingDay 最新是 1151224，休市日含 2026-12-25 → 2026-12-28
func TestParseMargin(t *testing.T)                // 9001 前日 100、今日 120 → ShortPrev == 100、ShortToday == 120
func TestParseHaltsAndPunish(t *testing.T)        // 處置起迄 "115/12/01～115/12/12"（以實際格式為準）→ From、To 正確；暫停交易沒有恢復日 → Until.IsZero()
func TestParseErrorsOmitValues(t *testing.T)      // 9001 的收盤價是 "abc" → 錯誤訊息含 "9001" 與 "ClosingPrice"，不含 "abc"
```

- [ ] **Step 2: 跑測試確認失敗**

Run: `go test ./internal/official`
Expected: FAIL（`ParseStockDayAll` 未定義）

- [ ] **Step 3: 實作解析器，`ExRights` 改用 `ParseLimits`**

- [ ] **Step 4: 跑測試確認通過**

Run: `go test ./internal/official`
Expected: PASS

- [ ] **Step 5: 用私有庫的實際回應各解析一次，只看筆數與日期，確認格式假設正確**

Run: 寫一個不 commit 的暫時程式（放在 scratchpad），對每個來源的最新版本呼叫解析器，只印筆數與日期
Expected: 全部解析成功；STOCK_DAY_ALL 的日期是最近的交易日。格式和假設不同時，修解析器、補虛構測試，再重跑

- [ ] **Step 6: Commit**

```bash
git add internal/official
git commit -m "feat: 每日快照端點解析器（日成交、漲跌停表、融券、暫停交易、處置、變更交易）"
```

---

### Task 5: 公司行動偵測與前向還原（`internal/daily`）

**Files:**
- Create: `internal/daily/actions.go`
- Test: `internal/daily/actions_test.go`

**Interfaces:**
- Consumes: `official.DayRow`、`official.LimitRow`（Task 4），`limits.Tick`，`adjust.Forward`
- Produces:
  - `type Event struct { backtest.Action; Kind string }`，`Kind` 是 `KindExRight`（預告表有這一天）或 `KindImplied`（沒有，例如減資、面額變更、分割）
  - `func Detect(code string, date time.Time, prevClose, ref decimal.Decimal, noticed bool) (Event, bool)`：`prevClose` 或 `ref` 不是正數時回傳 false；`|ref − prevClose| < limits.Tick(prevClose, date)` 時回傳 false；否則 `Action{Code, ExDate: date, Ratio: prevClose ÷ ref}`（`Cash` 為零）

- [ ] **Step 1: 寫失敗的測試**

```go
func TestDetect(t *testing.T) {
	// 前收 50、參考價 50 → 沒有事件
	// 前收 50、參考價 49（虛構除息 1 元）、noticed → Kind == KindExRight、Ratio == 50/49
	// 前收 20、參考價 25（虛構減資）、未預告 → Kind == KindImplied、Ratio == 0.8
	// 前收 0 → 沒有事件
}
// 隱含比例和現金股利的還原結果相同：
// 同一組虛構 bar（前收 50、除息日收盤 49.5），一份用 Action{Cash: 1}、一份用 Detect 產生的 Action，
// 兩次 adjust.Forward 的結果逐日相差不超過 0.0001
func TestImpliedMatchesCashAdjustment(t *testing.T)
```

- [ ] **Step 2: 跑測試確認失敗**

Run: `go test ./internal/daily`
Expected: FAIL（套件不存在）

- [ ] **Step 3: 實作 `Detect`**

- [ ] **Step 4: 跑測試確認通過**

Run: `go test ./internal/daily`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/daily
git commit -m "feat: 由參考價偵測公司行動，一律用隱含比例還原"
```

---

### Task 6: 從快照組出逐日資料（`internal/daily`）

**Files:**
- Create: `internal/daily/collect.go`
- Test: `internal/daily/collect_test.go`

**Interfaces:**
- Consumes: Task 1、2、4、5
- Produces:
  - `type Day struct { Date time.Time; Rows map[string]official.DayRow; Limits map[string]official.LimitRow; Short map[string]int64; Partial bool }`。`Short` 為 nil 表示當天融券缺漏；`Partial` 表示這一天沒有 STOCK_DAY_ALL，只從隔天的表補回前日收盤與融券前日餘額
  - `type Snapshot struct { Source string; FirstSeen time.Time; Body []byte }`，以及 `type Reader func(source string) ([]Snapshot, error)`：依 `FirstSeen` 由舊到新回傳某個來源的所有版本（正式程式用 `rawstore.Versions` 加 `rawstore.Read` 實作，測試直接傳虛構回應）
  - `func Collect(read Reader, h calendar.Holidays, from time.Time) (days []Day, gaps []time.Time, err error)`

  規則：
  - 每一版 STOCK_DAY_ALL 產生它 `Date` 那一天；同一天有多版時取最後一版。
  - TWT84U 依 `ParseLimits` 推定的日子歸到同一天；推定的日子沒有對應的 STOCK_DAY_ALL 時不使用。
  - MI_MARGN 取和那一版 STOCK_DAY_ALL 同一次快照（`FirstSeen` 相差不超過 `rawstore.SameRun`）的版本。它和前一個交易日的版本串得起來（兩天共同的代號中，至少 99% 的 `ShortPrev` 等於前一天的 `ShortToday`），才當作這一天的融券；第一天沒有前一天可比，直接採用。同一次快照沒有新版 MI_MARGN 時，這一天 `Short` 為 nil。
  - `gaps` 是 `h.Between(from, 最後一天)` 裡沒有 STOCK_DAY_ALL 的交易日。缺日的隔天若有 TWT84U，用它的 `PreviousDayPrice` 補一個 `Partial` 的 `Day`（只有收盤），融券用隔天 MI_MARGN 的 `ShortPrev` 補。補回的日子仍列在 `gaps`。

- [ ] **Step 1: 寫失敗的測試**

```go
func TestCollectBasic(t *testing.T)            // 兩個交易日各一版 STOCK_DAY_ALL、TWT84U、MI_MARGN → 兩個 Day，三種資料都在
func TestCollectLatestVersionWins(t *testing.T) // 同一 Date 兩版，第二版 9001 收盤不同 → 只有一個 Day，用第二版
func TestCollectIgnoresUnmatchedLimits(t *testing.T) // TWT84U 推定的日子沒有對應的日成交 → 該日 Limits 為空
func TestCollectMarginNotReused(t *testing.T)  // 第二天沒有新版 MI_MARGN → 第二天 Short == nil
func TestCollectMarginChainBroken(t *testing.T) // 第二天的前日餘額和第一天的今日餘額對不上 → 第二天 Short == nil
func TestCollectGapsSkipHolidays(t *testing.T) // 12-24 與 12-28 有資料、12-25 是休市日 → gaps 為空
func TestCollectGapFilledFromNextDay(t *testing.T) // 12-22 與 12-24 有資料、12-23 沒有，12-24 的 TWT84U 有前日價
                                                // → gaps == [12-23]，且 12-23 有 Partial Day、9001 收盤等於 12-24 的 PreviousDayPrice
```

- [ ] **Step 2: 跑測試確認失敗**

Run: `go test ./internal/daily`
Expected: FAIL（`Collect` 未定義）

- [ ] **Step 3: 實作 `Collect`**

- [ ] **Step 4: 跑測試確認通過**

Run: `go test ./internal/daily`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/daily
git commit -m "feat: 從每日快照組出逐日資料，處理多版本、無日期來源、融券串接與缺日"
```

---

### Task 7: 和 FinMind 歷史銜接（`internal/daily`、`internal/finmind`、`internal/bars`）

**Files:**
- Modify: `internal/bars/bars.go`（`Price` 加上 `Value int64`，`ParseFinMind` 讀 `Trading_money`）、`internal/bars/bars_test.go`
- Modify: `internal/finmind/finmind.go`（把 `cmd/build` 的 `loadFinMind` 搬過來成 `Latest`）、`cmd/build/main.go`（改用 `finmind.Latest` 與 `daily.History`，行為不變）
- Create: `internal/daily/history.go`（把 `cmd/build/main.go` 迴圈裡逐檔組裝價格與公司行動的那一段，原樣搬成函式）
- Create: `internal/daily/series.go`
- Test: `internal/daily/series_test.go`

**Interfaces:**
- Consumes: Task 5、6，`bars.Price`，`adjust.Forward`
- Produces:
  - `func finmind.Latest(root, manifest string, listDatasets ...string) (map[string]map[string][]byte, error)`：每個 dataset 與代號的最新回應；`listDatasets` 是沒有代號、整份回應一次查詢的 dataset（現在只有 `TaiwanStockSplitPrice`）
  - `func History(code string, fm map[string]map[string][]byte, splits []events.Split, cal []time.Time) (ps []bars.Price, acts []backtest.Action, err error)`：從 `cmd/build` 搬出來，含颱風休市順延、缺列補公告參考價推算的調整（`no_policy_row_filled`），邏輯不改
  - `func ParseFinMindShort(body []byte) (map[time.Time]int64, error)`：FinMind `TaiwanStockMarginPurchaseShortSale` 的融券今日餘額（欄位名稱以私有庫實際回應確認，預期是 `ShortSaleTodayBalance`）
  - `type Series struct { Code string; Dates []time.Time; Close, High, AdjClose []decimal.Decimal; Volume, Value []int64; Short []int64; ShortOK []bool; Events []Event; Untrusted []time.Time }`。`AdjClose` 用 `adjust.Forward`，歷史段的公司行動來自既有的事件組裝、前向段來自 `Detect`；`Untrusted` 是公司行動前一日收盤缺漏、還原價不可信的日子
  - `func Splice(code string, hist []bars.Price, histActs []backtest.Action, histShort map[time.Time]int64, days []Day, noticed func(code string, d time.Time) bool) (Series, error)`

  規則：
  - 歷史段取到 FinMind 的最後一天；前向段從它之後的下一個交易日開始。
  - 兩段重疊的日子（同一天兩邊都有），收盤價與成交股數必須相同，否則回傳錯誤。錯誤訊息只寫代號、日期與欄位名稱。
  - 前向段每一天的前一日收盤取 `Series` 的上一筆收盤；上一筆是缺日（不存在或只有 `Partial`）而且當天有公司行動時，該日列入 `Untrusted`。

- [ ] **Step 1: 寫失敗的測試**

```go
func TestSpliceJoins(t *testing.T)            // 歷史 3 天 + 前向 2 天 → 5 筆，日期遞增、沒有重複
func TestSpliceOverlapMismatch(t *testing.T)  // 重疊那天前向的成交股數是歷史的 1000 倍 → 錯誤，訊息含 "9001" 與 "Volume"，不含數值
func TestSpliceForwardEvent(t *testing.T)     // 前向第 2 天參考價比前收低（虛構除息）→ Events 一筆 KindExRight，AdjClose 在事件前的比值反映還原
func TestSpliceUntrustedAfterGap(t *testing.T) // 公司行動前一天是缺日 → Untrusted 含該日
func TestParseFinMindValue(t *testing.T)      // bars 套件：Trading_money 讀進 Value
func TestParseFinMindShort(t *testing.T)      // 虛構兩天融券餘額 → map 兩筆、值正確
```

`cmd/build` 改用 `finmind.Latest` 後，在本機用私有庫重跑一次，輸出的筆數統計和改動前完全相同。

- [ ] **Step 2: 跑測試確認失敗**

Run: `go test ./internal/daily ./internal/bars`
Expected: FAIL（`Splice` 未定義、`Value` 不存在）。`History` 是純搬移，不另寫新測試，靠 `cmd/build` 輸出不變來驗證

- [ ] **Step 3: 實作 `Value`、`finmind.Latest`、`History`、`ParseFinMindShort`、`Splice`**

- [ ] **Step 4: 跑測試確認通過，並重跑 `cmd/build`**

Run: `go test ./... && go run ./cmd/build`
Expected: PASS；`cmd/build` 印出的各項筆數和改動前相同

- [ ] **Step 5: Commit**

```bash
git add internal/bars internal/finmind internal/daily cmd/build
git commit -m "feat: FinMind 歷史與每日快照銜接成逐檔序列，重疊日核對單位"
```

---

### Task 8: 入口函式 `daily.Load` 與本機驗證

**Files:**
- Create: `internal/daily/load.go`
- Test: `internal/daily/load_test.go`
- Modify: `docs/plan.md`（勾選第一段）

**Interfaces:**
- Consumes: Task 1～7
- Produces（第二段的 `cmd/radar` 只用這個）：
  - `type Market struct { Series map[string]Series; Gaps []time.Time; LastDay time.Time; Status map[string]rawstore.SourceStatus; Halts []official.Halt; Disposals []official.Disposal; Altered []string; Holidays calendar.Holidays }`
  - `func Load(rawRoot, officialManifest, finmindManifest, holidaysPath, statusPath string) (Market, error)`：範圍是 `listing.On` 在 `LastDay` 仍上市的股票；暫停交易、處置、變更交易取各來源的最新一版

- [ ] **Step 1: 寫失敗的測試**

```go
func TestLoadFromFixtureStore(t *testing.T)
// 在 t.TempDir() 用 rawstore.Put 建一個虛構的私有庫：
// FinMind 兩檔（9001、9002）各 3 天歷史，快照 2 天（STOCK_DAY_ALL、TWT84U、MI_MARGN、TWTAWU 一筆 9002、newlisting 等）
// → Market.Series 有兩檔、各 5 筆；LastDay 是快照的第 2 天；Halts 含 9002；Gaps 為空
```

- [ ] **Step 2: 跑測試確認失敗**

Run: `go test ./internal/daily -run TestLoad`
Expected: FAIL（`Load` 未定義）

- [ ] **Step 3: 實作 `Load`**

- [ ] **Step 4: 跑測試確認通過，並在本機對私有庫實際跑一次**

Run: 寫一個不 commit 的暫時程式呼叫 `daily.Load`，只印檔數、`LastDay`、缺日數、事件數、`Untrusted` 數與執行時間
Expected: 檔數和上市家數相近；`LastDay` 是最近一次快照的交易日；執行時間遠低於 workflow 的 20 分鐘上限。記下執行時間，寫進 PR

- [ ] **Step 5: 更新 `docs/plan.md`，勾選第一段並附上 PR 編號，Commit**

```bash
git add internal/daily docs/plan.md
git commit -m "feat: daily.Load 一次載入盤前雷達需要的逐日資料"
```
