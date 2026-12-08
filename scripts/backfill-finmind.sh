#!/bin/zsh
# FinMind free-plan backfill: one range request per stock per dataset.
# Resumable: URLs already in data/manifest-finmind.jsonl are skipped, so just
# run it again after an interruption. Needs raw/ (clone of the private repo),
# the id list in raw/, and the token in ~/.config/finmind/token.
set -e
cd "$(dirname "$0")/.."
IDS=${1:-raw/finmind-ids-2026-12-08.txt}
END=${2:-2026-12-08}
export FINMIND_TOKEN=$(cat ~/.config/finmind/token)
go build -o raw/.finmind-bin ./cmd/finmind
for ds in TaiwanStockPrice TaiwanStockDividendResult TaiwanStockCapitalReductionReferencePrice \
          TaiwanStockMonthRevenue TaiwanStockInstitutionalInvestorsBuySell TaiwanStockMarginPurchaseShortSale; do
  echo "=== $(date '+%F %T') start $ds"
  raw/.finmind-bin -dataset $ds -ids-file "$IDS" -start 2011-01-01 -end "$END" -spacing 6500ms
done
echo "=== $(date '+%F %T') ALL DONE"
