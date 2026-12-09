# 資料來源

每日快照只走官方核准的途徑：TWSE 與 TPEx 的 OpenAPI。以下端點全部依官方 swagger 原始檔逐一核對過（核對日 2026-12-08）：

- TWSE：<https://openapi.twse.com.tw/v1/swagger.json>，共 143 個端點
- TPEx：<https://www.tpex.org.tw/openapi/swagger.json>，共 225 個端點

兩份 swagger 的所有端點都**沒有任何參數**，只提供最新一期資料，所以快照必須每天抓，漏掉的日子無法回補。

## 每日快照端點

| 名稱 | 官方說明 | URL | 資料日期欄位 |
|---|---|---|---|
| `twse_stock_day_all` | 上市個股日成交資訊 | `https://openapi.twse.com.tw/v1/exchangeReport/STOCK_DAY_ALL` | `Date` |
| `twse_mi_index` | 每日收盤行情-大盤統計資訊 | `https://openapi.twse.com.tw/v1/exchangeReport/MI_INDEX` | `日期` |
| `twse_mi_margn` | 集中市場融資融券餘額 | `https://openapi.twse.com.tw/v1/exchangeReport/MI_MARGN` | **無**（見下方注意事項） |
| `twse_punish` | 集中市場公布處置股票 | `https://openapi.twse.com.tw/v1/announcement/punish` | `Date`、`DispositionPeriod` |
| `twse_delisted` | 終止上市公司 | `https://openapi.twse.com.tw/v1/company/suspendListingCsvAndHtml` | `DelistingDate` |
| `twse_newlisting` | 最近上市公司（2011 年起每筆都有上市買賣日期，含已下市、櫃轉市、創新板） | `https://openapi.twse.com.tw/v1/company/newlisting` | `ApprovedListingDate`（民國 YYYMMDD；`ListingDate` 是空的） |
| `twse_exdiv_notice` | 上市股票除權除息預告表 | `https://openapi.twse.com.tw/v1/exchangeReport/TWT48U_ALL` | `Date` |
| `twse_halt` | 集中市場暫停交易證券 | `https://openapi.twse.com.tw/v1/exchangeReport/TWTAWU` | `TradingHaltDate`、`TradingResumptionDate` |
| `twse_revenue_listed` | 上市公司每月營業收入彙總表 | `https://openapi.twse.com.tw/v1/opendata/t187ap05_L` | `資料年月`、`出表日期` |
| `twse_tai50i` | 臺灣 50 指數歷史資料 | `https://openapi.twse.com.tw/v1/indicesReport/TAI50I` | `Date` |
| `twse_price_limits` | 上市個股股價升降幅度 | `https://openapi.twse.com.tw/v1/exchangeReport/TWT84U` | **無**；`LastTradingDay` 是前一個成交日 |
| `twse_companies` | 上市公司基本資料 | `https://openapi.twse.com.tw/v1/opendata/t187ap03_L` | `出表日期`；`上市日期`（西元 YYYYMMDD） |
| `twse_altered_trading` | 集中市場證券變更交易 | `https://openapi.twse.com.tw/v1/exchangeReport/TWT85U` | **無** |
| `tpex_daily_close` | 上櫃股票行情 | `https://www.tpex.org.tw/openapi/v1/tpex_mainboard_daily_close_quotes` | `Date` |
| `tpex_margin` | 上櫃股票融資融券餘額 | `https://www.tpex.org.tw/openapi/v1/tpex_mainboard_margin_balance` | `Date` |
| `tpex_exright` | 上櫃股票除權除息計算結果表 | `https://www.tpex.org.tw/openapi/v1/tpex_exright_daily` | `Date` |
| `tpex_disposal` | 上櫃處置有價證券資訊 | `https://www.tpex.org.tw/openapi/v1/tpex_disposal_information` | `Date`、`DispositionPeriod` |
| `tpex_3insti` | 上櫃股票三大法人買賣明細資訊 | `https://www.tpex.org.tw/openapi/v1/tpex_3insti_daily_trading` | `Date` |
| `tpex_revenue_otc` | 上櫃公司每月營業收入彙總表 | `https://www.tpex.org.tw/openapi/v1/mopsfin_t187ap05_O` | `資料年月`、`出表日期` |
| `tpex_companies` | 上櫃股票基本資料 | `https://www.tpex.org.tw/openapi/v1/mopsfin_t187ap03_O` | `Date`；`DateOfListing` |
| `tpex_emerging_companies` | 興櫃公司基本資料 | `https://www.tpex.org.tw/openapi/v1/mopsfin_t187ap03_R` | `Date`；`DateOfListing` |
| `tpex_cmode` | 上櫃股票變更交易、分盤交易、管理股票與停止交易資訊 | `https://www.tpex.org.tw/openapi/v1/tpex_cmode` | `Date` |

## 注意事項

- **`twse_mi_margn` 的回應沒有日期欄位。** 排程可能延遲十幾個小時，所以不能拿擷取時間當資料日期。解析時要另外推定資料日期，推定規則在解析器裡寫明並測試。
- **`twse_price_limits`（TWT84U）是官方的每日漲跌停價表**，欄位有本日漲停價、跌停價與開盤競價基準，作為自算漲跌停的前向對帳依據。回應沒有日期欄位；社群說法是每個交易日 08:30 更新（未查證）。排程的 5 個時段都在 21:47～05:47 之間，抓到的應該都是當天交易日的表，實際日期由解析器用 `LastTradingDay` 與交易日曆推定。注意：`PreviousDayLimitUp`/`PreviousDayLimitDown` 的官方說明是前日的買進與賣出揭示價，不是漲跌停價。
- **TWSE 的 OpenAPI 沒有這幾份報表：** 除權除息計算結果表（TWT49U）、三大法人（T86）、減資與面額變更恢復買賣參考價。前向期間的 TWSE 除權息參考價，改用除權息當天行情的「收盤價 − 漲跌」反推。
- **TPEx 的 OpenAPI 找不到股票的暫停交易與終止上櫃清單**，只有權證的版本。這兩項目前靠 FinMind 的歷史資料補，屬於已知缺口。
- **臺灣 50 報酬指數受 FTSE 授權限制**，原始值只放私有 repo，公開頁面只放年度彙總。

## 儲存位置

- **原始回應**：一律放私有 repo `twse-daily-radar-raw`，路徑是 `openapi/<名稱>/<sha256>.json.gz`。檔名是原始位元組的 sha256，內容與官方回應逐位元組相同。
- **公開雜湊清單**：公開 repo `data` 分支的 `data/manifest.jsonl`，每份新內容一行，記錄 `sha256`、來源、URL、大小與首次擷取時間（`first_seen`），私有資料也列在內。main 只收 PR，所以 bot 把每日清單推到 `data` 分支，push 時間照樣是證據；main 上的同名檔停在 2026-12-08。本機要用時：`git fetch origin data && git show origin/data:data/manifest.jsonl > data/manifest.jsonl`。
- **補記**：私有 repo 推送成功、公開清單推送失敗時，下一次執行看到檔案已在私有 repo 但清單沒有這一行，會補記一行（`first_seen` 是補記的時間）。
- **授權確認後**：某個資料集要改成公開原始資料，必須先完成三件事：親自打開它在政府資料開放平臺的頁面、改從該頁列出的資源 URL 擷取、在同一個 commit 加上 OGDL 顯名聲明。

## 容量

2026-12-08 實測，所有端點一天合計約 9.7 MB（未壓縮），其中 `tpex_daily_close` 占 5.3 MB。內容沒變的端點不會重複存。公開 repo 每天只多幾行雜湊清單。私有 repo 依約定，總量超過 1 GB 時，把已結束的年份打包成 Release 附件。

## FinMind 歷史回填（登記過的偏離）

歷史資料用 FinMind 的未還原原始表，屬於登記過的「偏離第一手原則」，還原價一律自己算。FinMind 的條款禁止再散布原始資料，所以原始回應只放私有 repo；公開清單只記雜湊值。

在本機一次跑完（要 Backer 方案，才能一次查詢全市場某一天）：

```sh
gh repo clone holmeslin/twse-daily-radar-raw raw   # raw/ 已列在 .gitignore
export FINMIND_TOKEN=$(cat ~/.config/finmind/token)  # 權限 600 的本機檔案，不在 repo 裡
go run ./cmd/finmind -per-date -dataset TaiwanStockPrice -start 2011-01-01 -end 2026-12-31
```

- **獨立的清單檔**：FinMind 的雜湊紀錄寫在 `data/manifest-finmind.jsonl`，和每日快照的 `data/manifest.jsonl` 分開，回填的 PR 才不會和 bot 每天的 commit 衝突。
- **可以重跑**：已經在 `data/manifest-finmind.jsonl` 裡的 URL 會從原始資料庫讀回，不會重抓，所以中斷後直接重跑同一行即可。
- **遇錯即停**：遇到第一個失敗就停止。FinMind 對連續的 4xx 回應會封鎖 IP 30 分鐘。
- **粗估量**：2011-01 到 2026-12 約 3,900 個交易日。每個逐日資料集約 3,900 次請求，以 Backer 每小時 1,600 次計，每個資料集約 2.5 小時。
- **跑完之後**：在 `raw/` 裡 commit 並 push 原始資料；公開清單的新增行走 PR。

- **颱風休市日的事件順延**：除權息結果表與減資表記的是原訂日期，遇到颱風停止交易時，會落在沒有任何一檔有行情的日子（2011 到 2026 年共 16 天，例如 2016-09-28 梅姬颱風，2314 的減資恢復買賣日）。組裝時把這類日期順延到下一個交易日，`cmd/build` 會印出順延筆數。
- **恢復交易或轉上市第一天的漲跌記成 0**：全市場組裝的 7,794 筆「收盤減漲跌不等於前一日收盤」中，7,723 筆發生在全 0 列（停牌）之後的第一天，31 筆在缺列之後的第一天，40 筆是櫃轉市的第一個上市交易日（40 筆都和官方上市日期吻合）。收盤價本身沒錯，只是漲跌欄的慣例和交易所不同，所以這類報告不代表價格有誤。
- **超出推算漲跌停的日子不讓成交**（擁有者決定，2026-12-09）：FinMind 會把實際有交易的日子記成全 0。例如 1418 在 2015-08-19、08-20 兩天記成全 0，恢復交易當天的價格卻比停牌前低了約 27%，剛好是三次 10% 跌停的幅度。這樣算出的漲跌停基準會過時，當天真正的漲跌停無從得知。接上面額變更後剩 284 天，回測一律當作無法成交，績效只會偏保守。
- **面額變更與分割**：用 `TaiwanStockSplitPrice`（2019-09 起，全市場一次查詢）。它涵蓋 `TaiwanStockParValueChange` 的 24 筆，數值完全相同，另外還有 ETF 的分割與反分割。股數倍數取分母不超過 10、換算回去和公告參考價差不到一個 tick 的最簡分數，例如 6548 在 2022-09-05 從 10 元變 4 元，倍數是 5/2。
- **FinMind 減資表的缺漏**：8101 在 2024-08-21 到 11-19 停牌後，價格變成停牌前的約 5.5 倍，看起來是減資，但減資表沒有這筆。3701（2016-12-23）和 2361（2011-04-26）也查不到原因。三天都已當作無法成交，原因待人工查 TWSE 公告。
- **歷史除權息參考價對帳**（2011-01-03 到 2026-12-07，共 12,455 筆）：11,594 筆和公告參考價吻合，差距在 0.01 元以內，其餘依原因分成四類。
  - 參考價等於前一日收盤價，共 565 筆，全部是「權」，其中 536 筆在股利政策表的同一天有現金增資認購。價格沒有調整，自算也不調整，結果一致。
  - 股利政策表缺列，共 293 筆。其中 263 筆是整檔股利政策都查不到（131 檔，111 檔已下市），27 筆是缺當年那一列或當天只有「不適用」列，3 筆是 2026-12 的新事件，FinMind 還沒更新。這些日子改用公告參考價推算調整（擁有者決定，2026-12-09）：除息補現金，除權與權息補換股比例，對帳結果記成 `no_policy_row_filled`，不算自算吻合。
  - 數值不符 3 筆：3454（2011-07-27）的公告參考價在 FinMind 是負值，屬於來源錯誤，2723（2018-06-21）則是股利政策表把配股率四捨五入到小數兩位，差 0.03%。6206（2012-08-17）推算出的調整比股利政策多約 5%，可能同一天另有現金增資，原因待人工查 TWSE 公告。

清單類資料集（例如終止上市清單）、月營收、處置股、暫停交易，要用全區間查詢還是逐日查詢，FinMind 文件沒有寫清楚。訂閱後先各發一次請求確認，再決定怎麼回填。

## 掛牌期間（股票範圍）

第一版只做上市普通股（2026-12-08 決定）。FinMind 的價格序列會混進興櫃、上櫃時期，所以每檔的掛牌期間改由 `internal/listing` 從三份官方 OpenAPI 推導：

| 來源 | 用途 |
|---|---|
| `twse_newlisting`（最近上市公司） | 2011 年起每家新上市公司的上市買賣日期，備註標出櫃轉市、創新板 |
| `twse_delisted`（終止上市公司） | 2001 年起每筆下市日期 |
| `twse_companies`（上市公司基本資料） | 現存公司的上市日期，補 2011 年以前上市、不在最近上市清單裡的公司 |

- **代號會重複使用**（例如 2301），所以用日期配對，不能只用代號串接。
- **不在範圍內**：TDR（91 開頭）、曾在創新板掛牌的股票。創新板只有合格投資人能交易，而且轉到一般板的日期沒有官方清單。
- **櫃轉市**：沒有上市首五日無漲跌幅的待遇（[證交所說明](https://www.twse.com.tw/downloads/zh/trading/introduce/introduce001.pdf)：適用初次上市普通股，不含上櫃轉上市），上市首日的漲跌停基準沿用上櫃最後一天的收盤。
- **對帳**（2026-12-08 的清單）：2011-01-03 推導出 758 家上市。逐年新上市與下市家數對照金管會「上市公司資本變動統計表」（data.gov.tw 103534）：2015～2021 年全部相同，只有 2016 年下市少 1 家，是 6 碼代號 911612，不在範圍內。2022～2025 年新上市各少 1、9、12、3 家，和同年被排除的創新板家數完全相同。
