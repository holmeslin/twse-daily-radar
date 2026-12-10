# twse-daily-radar

個人研究專案，每天保存臺灣證券交易所（TWSE）與證券櫃檯買賣中心（TPEx）OpenAPI 的快照，用歷史資料回測上市普通股的短中期選股規則。只做純多方、整張買賣，成交一律在訊號隔天開盤，成本照牌告手續費與證交稅計算。本專案不構成任何投資建議。

## 進度

專案分三個階段，每個階段結束時開一個閘門 PR，由擁有者合併才算通過。

| 階段 | 內容 | 狀態 |
|---|---|---|
| 一、資料層 | 每日快照、歷史回填、還原價、除權息與減資、面額變更、掛牌期間，並和官方公告對帳 | 程式完成，閘門等 0050 含息報酬對臺灣 50 報酬指數的對帳，需要涵蓋 2027 年 1 月除息 |
| 二、回測引擎 | 時點正確的日回測、成交規則、已知答案測試、滾動驗證（訓練 3 年／測試 1 年） | 程式完成，閘門要等階段一通過後用真實資料重跑 |
| 三、規則 | 從文獻挑出的三條候選規則，先 commit 登記假設與門檻，再回測 | 已挑選，等前兩個閘門通過才登記 |

## 資料與公開範圍

- **官方資料**只走 OpenAPI，由於端點都沒有參數、只提供最新一期，因此必須每天抓，漏掉的日子無法回補。端點清單與注意事項見 [`docs/data-sources.md`](docs/data-sources.md)。
- **歷史資料**來自 FinMind 的未還原原始表，還原價自己算。FinMind 的條款禁止再散布，原始回應只放私有庫，不進這個 repo。
- **這個 repo 公開的**只有程式、文件與雜湊清單，雜湊清單記錄每份原始回應的來源、抓取時間與 SHA-256，可以用來驗證私有庫的內容沒有被改過。文件、PR 與測試裡的數值是自行計算的比例或虛構值，不寫原始數值。

| 位置 | 內容 | 公開 |
|---|---|---|
| `data/manifest-finmind.jsonl` | FinMind 歷史回填的雜湊清單 | 是 |
| `data` 分支的 `data/manifest.jsonl` | 每日快照的雜湊清單，由排程 bot 推送 | 是 |
| 私有庫 `twse-daily-radar-raw` | 原始回應，以及由原始資料推導的對帳結果（`derived/`） | 否 |

## 每日排程

`.github/workflows/snapshot.yml` 每晚在 5 個錯開的時段執行（臺北時間 21:47 到隔天 05:47），抓完 22 個來源後跑前向除權息對帳。原始資料依內容雜湊存放，同一份資料重抓不會重複寫入，所以重跑沒有副作用。來源失敗時會重試，三次都失敗或對帳失敗時，原始資料照樣提交，但整次 run 會標成失敗。

手動觸發：

```bash
gh workflow run snapshot -f dry_run=false   # 實際存檔
gh workflow run snapshot                    # 預設 dry_run=true，只抓取與驗證
```

## 目錄

| 路徑 | 用途 |
|---|---|
| `cmd/snapshot` | 抓取每日 OpenAPI 快照，寫進私有庫與雜湊清單 |
| `cmd/finmind` | 從 FinMind 回填歷史資料，token 從環境變數 `FINMIND_TOKEN` 讀取 |
| `cmd/build` | 組裝回測用的市場資料，輸出歷史對帳報告到私有目錄 |
| `cmd/forward` | 前向除權息對帳：比較自算參考價與 TWSE 公告 |
| `internal/backtest` | 回測引擎、滾動驗證切分 |
| `internal/bars`、`adjust`、`events`、`limits`、`listing` | 日 K 組裝、還原價、公司行動、漲跌停、掛牌期間 |
| `internal/official`、`finmind`、`rawstore` | 官方資料對帳、FinMind 請求、原始資料庫與雜湊清單 |
| `docs/` | 資料來源、學習筆記、階段三候選規則研究 |

## 開發

需要 Go（版本見 `go.mod`）。

```bash
go test ./...
```

測試資料一律手寫，代號與數值都是虛構的。`cmd/build` 與 `cmd/forward` 需要私有庫，預設讀取 clone 在 `raw/` 的副本，這個目錄已列在 `.gitignore`。程式碼一律透過 PR 合併進 `main`。

## 延伸閱讀

- [`docs/data-sources.md`](docs/data-sources.md)：端點、欄位與歷史對帳結果
- [`docs/learning/phase1.md`](docs/learning/phase1.md)：階段一用到的概念，以及不這樣做會算錯的例子
- [`docs/research/phase3-candidates.md`](docs/research/phase3-candidates.md)：階段三候選規則與文獻
