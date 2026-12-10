# 盤前雷達第二段：出場事件、持股與頁面 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 每次 snapshot 之後產生私有的 `radar/latest.html`，列出全市場出場 15 檔、持股四種狀態、資料與來源狀態的警示。這一段完成後頁面就能每天用；進場區先顯示「第三段實作」。

**Architecture:** 新增 `internal/radar`（預期使用日與新鮮度、出場事件、持股判斷、HTML 產生），`cmd/radar` 只負責讀檔、呼叫 `daily.Load` 與 `internal/radar`、寫出頁面。`daily.Market` 補上名稱、最後一天的漲跌停表與上市期間。`snapshot.yml` 在前向對帳之後跑 `cmd/radar`，輸出只進私有庫，公開 log 只印成功或失敗。

**Tech Stack:** Go（版本見 `go.mod`）、`html/template`、`embed`、`github.com/shopspring/decimal`。不新增相依套件。

**Spec:** `docs/superpowers/specs/2026-12-10-premarket-radar-design.md`（〈實作順序〉第 2 段、〈隱私〉、〈產生與存放〉、〈來源狀態與資料日期〉、〈缺日的容忍度〉、〈持股檔〉、〈出場事件〉、〈持股的四種狀態〉、〈過期偵測〉、〈畫面〉、〈版面〉、〈測試〉）

## Global Constraints

- 測試資料一律手寫，代號用 `9001`～`9099`，數值虛構。`raw/` 裡的任何數值、持股內容不得進測試、註解、commit 或 PR。
- 程式碼註解、commit 訊息、PR 內文、頁面文案用繁體中文，依臺灣用語，全形標點；識別字保留英文。標題與標籤不加句號，不用驚嘆號。
- 金額與價格一律用 `decimal.Decimal`，不經過 `float64`。
- 隱私：`cmd/radar` 不呼叫 `rawstore.Put`，不寫任何東西到公開路徑；錯誤訊息只寫列號、欄位名稱與來源名稱，不寫持股內容或原始數值。workflow 的 radar 步驟把 stdout 與 stderr 全部導到 `raw/radar/run.log`，公開 log 只印「成功」或「失敗」。禁止 `actions/upload-artifact`、`$GITHUB_STEP_SUMMARY`、`::error::`。
- 頁面不從外部網路載入任何資源；字型 `"PingFang TC", "Noto Sans TC", "Noto Sans CJK TC", sans-serif`；`<html lang="zh-Hant">`；數字 `font-variant-numeric: tabular-nums`；`line-break: strict`；行高 1.6。
- 畫面（unslop）：中性灰階，唯一的強調色只用在警示列；損益紅漲綠跌，其他欄位不上色；不用漸層、陰影、發光、emoji、符號圖示、動畫；間距 4px 的倍數。
- 頁面內容只隨輸入改變，不寫產生時間。
- 預期使用日：產生時臺北時間 15:00 以後是下一個交易日，否則是當天（當天不是交易日則是下一個交易日）。
- 出場事件以預期使用日判斷，依序：暫停交易、處置、變更交易、前一交易日收在跌停價。C5 不是出場事件。
- 持股判斷順序：無法判斷 → 建議賣出 → 建議加買 → 續抱；續抱只能在所有檢查都實際跑過時顯示。
- 窗的缺日容忍：有效天數不得少於窗長的 95%，Partial 日不算有效。
- 每個 commit 前跑 `gofmt -l . && go vet ./... && go test ./...`，全部乾淨。

## Review Focus

1. 資料過期（最後一天不是預期使用日的前一個交易日）：持股全部「無法判斷」、警示列出現，不能顯示續抱。測試放在 Task 4。
2. `holdings.csv` 某一列格式錯（股數不是整數、日期格式錯、規則不認得）：整份拒絕，錯誤只寫列號與欄位，頁面持股區顯示「持股檔有錯誤」，不能略過那一列只顯示其餘持股。測試放在 Task 4 與 Task 6。
3. 同一檔同時有多種出場事件：只出現一次，排在最優先事件那一級，事件欄列出全部。測試放在 Task 3。
4. 處置或暫停交易從預期使用日才開始（明天才生效）：仍算出場事件；已經結束的不算。測試放在 Task 3。
5. 持股的 `first_buy_date` 之後有公司行動（含 FinMind 歷史段的除權息）：加註「股數可能需要更新」。測試放在 Task 4。

---

### Task 1: `daily.Market` 補上名稱、最後一天的漲跌停表與上市期間

**Files:**
- Modify: `internal/official/daily.go`（`DayRow` 加 `Name`）、`internal/official/daily_test.go`
- Modify: `internal/daily/load.go`（`Market` 加三個欄位）、`internal/daily/load_test.go`

**Interfaces:**
- Consumes: `official.ParseStockDayAll`、`daily.Collect` 的 `[]Day`、`daily.Periods`。
- Produces:
  - `official.DayRow.Name string`（STOCK_DAY_ALL 的 `Name`）。
  - `daily.Market.Names map[string]string`：LastDay 那份日成交的代號對名稱。
  - `daily.Market.LastLimits map[string]official.LimitRow`：LastDay 那天的漲跌停表；那天沒有表時為 nil。
  - `daily.Market.Periods []listing.Period`：`Load` 已經算出的上市期間。

- [ ] **Step 1: 寫失敗的測試**

`TestParseStockDayAll` 的虛構列加上 `"Name":"虛構一"`，斷言 `rows[0].Name == "虛構一"`。`TestLoad`（既有的 fixture store 測試）加斷言：`m.Names["9001"]` 等於 fixture 最後一天那份日成交的名稱；`m.LastLimits["9001"].Down` 等於 fixture 最後一天漲跌停表的跌停價；`len(m.Periods) > 0`。另加 `TestLoadNoLimitsOnLastDay`：最後一天沒有漲跌停表時 `m.LastLimits == nil`。

- [ ] **Step 2: 跑測試確認失敗**

Run: `go test ./internal/official ./internal/daily -run 'ParseStockDayAll|TestLoad'`
Expected: FAIL（`Name`、`Names`、`LastLimits`、`Periods` 未定義）

- [ ] **Step 3: 實作**

`Name` 用 `c.str("Name")`。`Load` 在第二次 `Collect` 之後，從 `days` 最後一筆取 `Rows` 的名稱與 `Limits`（`Partial` 的日子沒有 `Rows`，所以取最後一筆非 Partial 的）。

- [ ] **Step 4: 跑測試確認通過**

Run: `gofmt -l . && go vet ./... && go test ./...`
Expected: 全部 ok

- [ ] **Step 5: Commit**

```bash
git add internal/official internal/daily
git commit -m "feat: Market 補上股票名稱、最後一天的漲跌停表與上市期間"
```

---

### Task 2: 預期使用日、資料新鮮度與來源狀態（`internal/radar/context.go`）

**Files:**
- Create: `internal/radar/context.go`
- Test: `internal/radar/context_test.go`

**Interfaces:**
- Consumes: `calendar.Holidays`（`IsTradingDay`、`Next`、`Prev`、`HasYear`）、`rawstore.SourceStatus`、`daily.Market`。
- Produces:
  - `var Taipei = time.FixedZone("Asia/Taipei", 8*3600)`（臺灣沒有夏令時間，固定時區讓 CI 不依賴 tzdata）。
  - `func UseDay(now time.Time, h calendar.Holidays) time.Time`：回傳 UTC 午夜的日期。
  - `var Sources = []string{"twse_stock_day_all", "twse_price_limits", "twse_mi_margn", "twse_halt", "twse_punish", "twse_altered_trading", "twse_exdiv_notice"}`：雷達用到的來源，頁首只列這些。
  - `type Warning struct{ Text string }`
  - `func Check(m daily.Market, use time.Time) (fresh bool, warns []Warning)`：
    - `fresh` 為真當且僅當 `m.LastDay.Equal(m.Holidays.Prev(use))`。不新鮮時警示「資料過期：最新資料是 YYYY-MM-DD，預期使用日是 YYYY-MM-DD」。
    - `!m.Holidays.HasYear(use.Year())` 時警示「休市日檔沒有 YYYY 年的資料，交易日只扣週末」。
    - `Sources` 裡每個來源：沒有狀態，或 `LastError != ""`，或 `LastSuccess` 早於 `Prev(use)` 當天臺北 14:00，警示「來源 X：最後成功 YYYY-MM-DD HH:MM」（沒有成功過寫「從未成功」）。
    - `len(m.Gaps) > 0` 時警示「缺日 N 天」，日期列在頁尾。
    - `m.SkippedLimits > 0` 時警示「漲跌停表有 N 個版本解析失敗」。

- [ ] **Step 1: 寫失敗的測試**

```go
func TestUseDay(t *testing.T) {
	h, _ := calendar.Parse(strings.NewReader("2026-12-25\n")) // 虛構休市日
	at := func(s string) time.Time { tm, _ := time.ParseInLocation("2006-01-02 15:04", s, Taipei); return tm }
	cases := []struct{ now, want string }{
		{"2026-12-21 08:00", "2026-12-21"}, // 週一盤前：當天
		{"2026-12-21 14:59", "2026-12-21"},
		{"2026-12-21 15:00", "2026-12-22"}, // 盤後：下一個交易日
		{"2026-12-24 21:47", "2026-12-28"}, // 跨休市日與週末
		{"2026-12-26 09:00", "2026-12-28"}, // 週六：下一個交易日
	}
	// 每個 case 斷言 UseDay(at(now), h) 等於 want（UTC 午夜）
}
```

`TestCheck` 用手寫的 `daily.Market`：LastDay 等於 `Prev(use)`、所有來源成功且新鮮 → `fresh == true`、沒有警示；LastDay 早一天 → `fresh == false`、有「資料過期」；`twse_halt` 的 `LastError` 非空 → 有一則提到 `twse_halt` 的警示；`tpex_daily_close` 失敗 → 沒有警示（不在 `Sources`）；`Holidays` 沒有當年 → 有休市日警示。

- [ ] **Step 2: 跑測試確認失敗**

Run: `go test ./internal/radar -run 'UseDay|Check'`
Expected: FAIL（套件不存在）

- [ ] **Step 3: 實作 `UseDay` 與 `Check`**

- [ ] **Step 4: 跑測試確認通過**

Run: `gofmt -l . && go vet ./... && go test ./...`
Expected: 全部 ok

- [ ] **Step 5: Commit**

```bash
git add internal/radar
git commit -m "feat: 盤前雷達的預期使用日、資料新鮮度與來源警示"
```

---

### Task 3: 出場事件與全市場出場清單（`internal/radar/exits.go`）

**Files:**
- Create: `internal/radar/exits.go`
- Test: `internal/radar/exits_test.go`

**Interfaces:**
- Consumes: `daily.Market`（`Series`、`Halts`、`Disposals`、`Altered`、`LastLimits`、`Periods`、`LastDay`、`Holidays`）、`listing.On`、`limits.Compute`。
- Produces:
  - `type ExitKind int`，常數依優先順序 `Halt`、`Disposal`、`Altered`、`LimitDown`；`func (k ExitKind) String() string` 回傳「暫停交易」「處置」「變更交易」「前日跌停」。
  - `func Common(code string) bool`：4 碼、第一碼 1～9、不以 `91` 開頭（排除 ETF 與 TDR）。
  - `func AvgValue(s daily.Series, n int) (decimal.Decimal, bool)`：最後 n 個 Dates 中非 Partial 的成交金額平均；有效天數少於 `ceil(0.95*n)` 時回傳 false。
  - `type Exit struct{ Code, Name string; Kinds []ExitKind; AvgValue decimal.Decimal; AvgOK bool }`
  - `func Exits(m daily.Market, use time.Time) []Exit`：範圍是 `Common` 且 `listing.On(m.Periods, use)` 仍上市、且在 `m.Series` 裡的股票，回傳**全部**有事件的股票，排序：最優先事件的等級，同級依 `AvgValue` 由大到小（`AvgOK` 為 false 的排在同級最後），再依代號。
  - 事件判斷：
    - 暫停交易：`From <= use` 且（`Until` 為零或 `use < Until`）。
    - 處置：`From <= use <= To`。
    - 變更交易：代號在 `m.Altered`。
    - 前日跌停：該檔最後一筆 Dates 等於 `m.LastDay`、非 Partial，且收盤等於跌停價。跌停價取 `m.LastLimits[code].Down`；沒有表或為零時用 `limits.Compute(m.LastDay, base, base)` 的 down，base 是序列中前一筆正的收盤。

- [ ] **Step 1: 寫失敗的測試**

`TestExits` 用手寫 `daily.Market`（`use` = 2026-12-22，`LastDay` = 2026-12-21）：

- 9001 暫停交易 `From` 12-22、`Until` 零 → 有 `Halt`（明天才開始也算）。
- 9002 處置 12-01～12-18 → 沒事件（已結束）；9003 處置 12-15～12-22 → `Disposal`。
- 9004 同時在 `Altered` 與處置中 → 只出現一次，`Kinds == [Disposal, Altered]`，排在處置那一級。
- 9005 收盤等於 `LastLimits` 的跌停價 → `LimitDown`；9006 沒有 `LastLimits` 列、收盤等於由前收算出的跌停價 → `LimitDown`。
- 0050（ETF）在 `Altered` → 不出現；9007 在 `Periods` 中 12-22 已下市 → 不出現。
- 同級排序：處置級的 9003 `AvgValue` 大於 9004 → 9003 在前。

`TestAvgValue`：20 天中 1 天 Partial → OK（19 ≥ 19）；2 天 Partial → 不 OK；平均值不含 Partial 日。

`TestCommon`：`9001` 真、`0050` 假、`9101` 假、`910322` 假。

- [ ] **Step 2: 跑測試確認失敗**

Run: `go test ./internal/radar -run 'Exits|AvgValue|Common'`
Expected: FAIL（未定義）

- [ ] **Step 3: 實作**

- [ ] **Step 4: 跑測試確認通過**

Run: `gofmt -l . && go vet ./... && go test ./...`
Expected: 全部 ok

- [ ] **Step 5: Commit**

```bash
git add internal/radar
git commit -m "feat: 盤前雷達的出場事件與全市場出場清單"
```

---

### Task 4: 持股檔與持股四種狀態（`internal/radar/holdings.go`）

**Files:**
- Create: `internal/radar/holdings.go`
- Test: `internal/radar/holdings_test.go`

**Interfaces:**
- Consumes: `daily.Market`、Task 2 的 `fresh`、Task 3 的 `Exits` 與 `Common`、`calendar.Holidays.Between`。
- Produces:
  - `type Holding struct{ Code string; Shares int64; FirstBuy time.Time; AvgCost decimal.Decimal; Rule string }`
  - `func ParseHoldings(r io.Reader) ([]Holding, error)`：表頭必須是 `code,shares,first_buy_date,avg_cost,rule`；`shares` 正整數，`first_buy_date` 是 `YYYY-MM-DD`，`avg_cost` 正數，`rule` 是 `C1`、`C3`、`其他`；同一代號出現兩次是錯誤。錯誤訊息格式「holdings.csv 第 N 列：欄位 X 格式錯誤」，不含欄位值。空檔（只有表頭或零位元組）回傳空切片。
  - `type State int`，常數 `Unknown`（無法判斷）、`Sell`（建議賣出）、`Add`（建議加買）、`Hold`（續抱）；`String()` 回傳中文。
  - `type HoldingRow struct{ Holding; Name string; State State; Reasons, Notes []string; Days int; PnL, PnLPct decimal.Decimal; PnLOK bool }`
  - `const MaxHoldDays = 40`
  - `func Classify(hs []Holding, m daily.Market, use time.Time, fresh bool, exits []Exit, entries []string) []HoldingRow`，依序判斷：
    1. 無法判斷：不是 `Common` 或不在 `m.Series`（「不在涵蓋範圍」）；`!fresh`（「資料過期」）；該檔最後一筆 Dates 不是 `m.LastDay` 或是 Partial（「最新一天缺資料」）；`m.LastDay` 在該檔 `Untrusted`（「還原價不可信」）；`rule` 是 C1 或 C3 而該規則尚未實作（「C1 尚未實作」「C3 尚未實作」，第三、四段實作後移除）。
    2. 建議賣出：有出場事件（原因寫事件名稱）；`rule` 是 C1 或 C3 且 `Days >= MaxHoldDays`（「持有達 40 個交易日 · 未驗證」）。
    3. 建議加買：沒有賣出理由、代號在 `entries`，且 `(Shares + 1000) × 最新收盤 <= 1,000,000`。
    4. 續抱。
  - `Days` = `len(h.Between(FirstBuy, use)) - 1`（`FirstBuy` 當天算 0）。損益用最新**未還原**收盤：`PnL = (close − AvgCost) × Shares`，`PnLPct = close ÷ AvgCost − 1`；最新收盤不可得時 `PnLOK` 為 false。
  - 註記（任何狀態都可加）：`FirstBuy` 之後有公司行動時「股數可能需要更新」，判斷方式是該檔 `AdjClose[i]/Close[i]` 在 `FirstBuy` 當天（或之後第一筆）與最後一天不相等；`use` 當天是該檔 `Events` 的 ExDate 時「今天除權息」。C5 擁擠與接近出場留到第三段。
  - 結果依狀態（賣出、加買、續抱、無法判斷）再依代號排序。

- [ ] **Step 1: 寫失敗的測試**

`TestParseHoldings`：正常兩列；空檔回傳空切片、無錯誤；`shares` 為 `abc`、日期 `2026/12/01`、規則 `C9`、代號重複，各自回傳錯誤，錯誤字串含「第 2 列」與欄位名稱、不含 `abc`、`2026/12/01`、`C9`。

`TestClassify`（手寫 `daily.Market`，`use` = 2026-12-22）：
- 9001 `其他`、有處置 → `Sell`，Reasons 含「處置」。
- 9002 `其他`、在 `entries`、市值加一張不超過 100 萬 → `Add`。
- 9003 `其他`、同時在出場清單與 `entries` → 只會是 `Sell`。
- 9004 `其他`、在 `entries` 但市值加一張超過 100 萬 → `Hold`。
- 9005 `C3` → `Unknown`，Reasons 含「C3 尚未實作」。
- 0050 → `Unknown`「不在涵蓋範圍」。
- `fresh == false` 時所有持股都是 `Unknown`「資料過期」。
- 9006 `LastDay` 在 `Untrusted` → `Unknown`。
- 9007 `AdjClose/Close` 在 `FirstBuy` 與最後一天不同 → Notes 含「股數可能需要更新」。
- 9008 `其他`、虛構收盤 55、成本 50、1000 股 → `PnL == 5000`、`PnLPct == 0.1`。
- `Days`：`FirstBuy` 12-18（週五）、`use` 12-22 → 2。

- [ ] **Step 2: 跑測試確認失敗**

Run: `go test ./internal/radar -run 'Holdings|Classify'`
Expected: FAIL（未定義）

- [ ] **Step 3: 實作**

- [ ] **Step 4: 跑測試確認通過**

Run: `gofmt -l . && go vet ./... && go test ./...`
Expected: 全部 ok

- [ ] **Step 5: Commit**

```bash
git add internal/radar
git commit -m "feat: 持股檔解析與持股四種狀態"
```

---

### Task 5: HTML 頁面（`internal/radar/page.go`）

**Files:**
- Create: `internal/radar/page.go`、`internal/radar/page.html.tmpl`（`//go:embed`）
- Test: `internal/radar/page_test.go`、`internal/radar/testdata/page.golden.html`

**Interfaces:**
- Consumes: Task 2 的 `Warning`、Task 3 的 `Exit`、Task 4 的 `HoldingRow`。
- Produces:
  - `type Page struct{ Use, DataDay time.Time; Sources []SourceLine; Warnings []Warning; Holdings []HoldingRow; HoldingsErr bool; NoHoldings bool; Exits []Exit; ExitTotal int; Gaps []time.Time }`
  - `type SourceLine struct{ Name string; OK bool; LastSuccess time.Time }`
  - `func Render(w io.Writer, p Page) error`（`html/template`）。

**版面與文案**（依 spec〈版面〉，桌機由上到下；寬度 ≤ 720px 改單欄，順序不變）：

1. 頁首：「盤前雷達」、預期使用日、資料日期、來源狀態（每個來源一個詞，失敗的寫「失敗」）。
2. 警示列：`Warnings` 非空時才出現，每則一行；JavaScript 判定過期時在最前面插入「資料過期：這是 YYYY-MM-DD 的頁面」。這是頁面上唯一使用強調色的地方。
3. 我的持股：建議賣出（代號、名稱、規則、損益、原因）與建議加買 · 未驗證（第二段固定為空，顯示「無」）並排；下方續抱（代號、名稱、規則、持有天數、損益、備註）、無法判斷（代號、名稱、原因）。`NoHoldings` 時整區只寫「沒有持股資料」；`HoldingsErr` 時寫「持股檔有錯誤，詳見 radar/run.log」。
4. 全市場進場 15 檔 · 未驗證：第二段寫「C3 在第三段實作，C1 在第四段實作 · C2：缺資料」。全市場出場 15 檔：#、代號、名稱、事件、20 日均成交金額（百萬元，整數，算不出寫「—」），下方「共 N 檔有事件，顯示前 15 檔」。
5. 頁尾：暫定參數（持有上限 40 個交易日）、缺日日期、與正式規則的差異（每日重排、損益不含股利）、資料來源（臺灣證券交易所 OpenAPI、FinMind）、「設計依 unslop（heydamir/unslop，CC BY 4.0）」。

**樣式值**（內嵌 `<style>`，`:root` 變數）：

```css
--bg: #f7f7f6; --surface: #ffffff; --text: #1d1d1f; --muted: #6e6e73; --line: #e3e3e1;
--accent-bg: #fbeee0; --accent-text: #7a3b00;   /* 只給警示列 */
--up: #c62828; --down: #1b7a3a;                  /* 紅漲綠跌，只給損益 */
--radius: 8px; --radius-inner: 4px;
font-size: 15px; line-height: 1.6; h1 20px/600; h2 16px/600; 表格 14px
```

「未驗證」標籤：`--muted` 文字、`--line` 外框、`--radius-inner` 圓角，不用強調色。數字欄靠右。

**過期偵測 JavaScript**（內嵌，約 15 行）：`<body data-use="YYYY-MM-DD">`；用 `Intl.DateTimeFormat('en-CA', {timeZone: 'Asia/Taipei', year, month, day, hour, hourCycle: 'h23'})` 取臺北的今天與小時；`today > use` 或（`today == use` 且 `hour >= 15`）時，在警示列前面加一列文字並讓警示列顯示。沒有 JavaScript 時頁首照樣寫出預期使用日。

- [ ] **Step 1: 寫失敗的測試**

`TestRenderGolden`：手寫一份涵蓋所有區塊的 `Page`（兩則警示、每種持股狀態各一列、16 檔出場、兩個缺日），輸出與 `testdata/page.golden.html` 比對；`-update` 旗標重寫 golden。另斷言：輸出含 `lang="zh-Hant"`、不含 `http://`、`https://`（頁尾的來源名稱寫成文字、不放連結）、不含 `<link`、`@import`、`linear-gradient`、`box-shadow`；出場表剛好 15 列；`Warnings` 為空時沒有警示列元素（但保留給 JavaScript 用的隱藏容器）。

`TestRenderNoHoldings`、`TestRenderHoldingsErr`：各自的文字出現、持股表不出現。

- [ ] **Step 2: 跑測試確認失敗**

Run: `go test ./internal/radar -run Render`
Expected: FAIL（未定義）

- [ ] **Step 3: 實作模板、樣式與 `Render`，`go test ./internal/radar -run Render -update` 產生 golden，逐段看過 golden 內容符合上面的版面與文案**

- [ ] **Step 4: 用瀏覽器開一次 golden，桌機與 720px 以下各看一次，確認沒有 AI 味（對照上面的樣式限制），並開關 JavaScript 各看一次**

- [ ] **Step 5: 跑測試確認通過**

Run: `gofmt -l . && go vet ./... && go test ./...`
Expected: 全部 ok

- [ ] **Step 6: Commit**

```bash
git add internal/radar
git commit -m "feat: 盤前雷達 HTML 頁面（內嵌樣式與過期偵測）"
```

---

### Task 6: `cmd/radar`

**Files:**
- Create: `cmd/radar/main.go`
- Test: `cmd/radar/main_test.go`

**Interfaces:**
- Consumes: `daily.Load`、Task 2～5 的全部。
- Produces: 指令 `go run ./cmd/radar -raw raw -official-manifest pub/data/manifest.jsonl -finmind-manifest data/manifest-finmind.jsonl -holidays raw/holidays.txt -status raw/status/sources.json -holdings raw/holdings.csv -out raw/radar`。

行為：

- `run(args []string, now time.Time, load func() (daily.Market, error), stdout, stderr io.Writer) error`；`main` 傳入用旗標呼叫 `daily.Load` 的 `load`，測試傳入回傳手寫 `daily.Market` 的 `load`。
- 持股檔不存在 → `NoHoldings`；解析錯誤 → `HoldingsErr`，錯誤寫到 stderr（只有列號與欄位），頁面照樣產生，最後回傳錯誤讓 workflow 標成失敗。
- `entries` 第二段傳空切片。
- 輸出 `out/latest.html` 與 `out/YYYY-MM-DD.html`（預期使用日），都先寫 `.tmp` 再改名；內容相同時不改寫檔案。
- stdout 只印「完成」；錯誤寫 stderr。不印任何筆數、代號或持股內容。

- [ ] **Step 1: 寫失敗的測試**

`TestRunPrivacy`：`load` 回傳手寫的 `daily.Market`（代號 9001），暫存目錄的 `holdings.csv` 寫一列 `9001,abc,2026-12-01,50,其他`；呼叫 `run`；斷言回傳錯誤、stdout 與 stderr 合起來不含 `9001`、`abc`、`50`；`latest.html` 存在且含「持股檔有錯誤」。

`TestNoPublicWrites`：掃 `cmd/radar` 與 `internal/radar` 的非測試 `.go` 檔，斷言沒有 `rawstore.Put`、`rawstore.Hash`、`manifest` 的寫入（字串比對 `rawstore.Put` 與 `os.OpenFile(`…`manifest` 即可），讓頁面與持股不會進公開雜湊清單。

`TestRunWritesDatedFile`：正常持股；`now` 固定為臺北 2026-12-21 21:47；斷言產生 `latest.html` 與 `2026-12-22.html`，內容相同；再跑一次，兩個檔案的修改時間不變。

- [ ] **Step 2: 跑測試確認失敗**

Run: `go test ./cmd/radar`
Expected: FAIL（套件不存在）

- [ ] **Step 3: 實作**

- [ ] **Step 4: 對真實私有庫跑一次（不 commit 輸出）**

Run: `go run ./cmd/radar -raw raw -official-manifest <origin/data 的 manifest 解到 scratchpad> -finmind-manifest data/manifest-finmind.jsonl -holidays raw/holidays.txt -status raw/status/sources.json -holdings <scratchpad 裡的虛構持股檔> -out <scratchpad>`，記下執行時間（要遠低於 20 分鐘）。在瀏覽器打開產生的頁面看一次。報告只寫執行時間、出場總檔數與警示則數，不寫代號或數值。

- [ ] **Step 5: 跑測試確認通過**

Run: `gofmt -l . && go vet ./... && go test ./...`
Expected: 全部 ok

- [ ] **Step 6: Commit**

```bash
git add cmd/radar
git commit -m "feat: cmd/radar 產生私有的盤前雷達頁面"
```

---

### Task 7: workflow 與計畫更新

**Files:**
- Modify: `.github/workflows/snapshot.yml`
- Modify: `docs/plan.md`

- [ ] **Step 1: 在「Reconcile ex-rights going forward」之後、「Commit raw bodies (private)」之前加一步**

```yaml
      # 頁面、持股與執行紀錄只進私有庫；公開 log 只印成功或失敗，不印任何筆數或錯誤內容。
      - name: Radar
        id: radar
        if: env.DRY_RUN != 'true'
        continue-on-error: true
        run: |
          mkdir -p raw/radar
          if go run ./cmd/radar -raw raw -official-manifest pub/data/manifest.jsonl \
               -finmind-manifest data/manifest-finmind.jsonl -holidays raw/holidays.txt \
               -status raw/status/sources.json -holdings raw/holdings.csv -out raw/radar \
               > raw/radar/run.log 2>&1; then
            echo "成功"
          else
            echo "失敗"
            exit 1
          fi
```

最後一步的條件加上 `|| steps.radar.outcome == 'failure'`。

- [ ] **Step 2: 檢查 workflow 沒有 `upload-artifact`、`GITHUB_STEP_SUMMARY`、`::error::`**

Run: `grep -nE 'upload-artifact|GITHUB_STEP_SUMMARY|::error::' .github/workflows/*.yml`
Expected: 沒有輸出

- [ ] **Step 3: 更新 `docs/plan.md`**

盤前雷達第二段打勾並註記「（PR 待開）」，狀態一覽改成「第二段完成，頁面可用」，最後更新日期改成當天。

- [ ] **Step 4: Commit**

```bash
git add .github/workflows/snapshot.yml docs/plan.md
git commit -m "ci: snapshot 之後產生盤前雷達頁面；計畫勾選第二段"
```

- [ ] **Step 5: 合併後的人工確認（擁有者）**

手動觸發 `gh workflow run snapshot -f dry_run=false`，確認公開 log 的 Radar 步驟只有「成功」或「失敗」，私有庫出現 `radar/latest.html` 與 `radar/run.log`。
