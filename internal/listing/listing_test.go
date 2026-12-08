package listing

import (
	"reflect"
	"testing"
	"time"
)

// 測試資料一律手寫，公司與日期為虛構。

func d(s string) time.Time { t, _ := time.Parse(time.DateOnly, s); return t }

func TestPeriods(t *testing.T) {
	newlisting := []byte(`[
		{"Code":"1001","Company":"甲","ApprovedListingDate":"1050310","Note":""},
		{"Code":"1002","Company":"乙","ApprovedListingDate":"1060801","Note":"櫃轉市"},
		{"Code":"1003","Company":"丙","ApprovedListingDate":"1100105","Note":""},
		{"Code":"1004","Company":"丁-創","ApprovedListingDate":"1120818","Note":"創新板"},
		{"Code":"1005","Company":"戊","ApprovedListingDate":"","Note":""},
		{"Code":"9101","Company":"某存託憑證","ApprovedListingDate":"1050101","Note":""}]`)
	delisted := []byte(`[
		{"DelistingDate":"108/06/03","Company":"丙舊","Code":"1003"},
		{"DelistingDate":"113/02/20","Company":"丙","Code":"1003"},
		{"DelistingDate":"101/09/17","Company":"己","Code":"1006"},
		{"DelistingDate":"103/01/02","Company":"某存託憑證","Code":"910101"},
		{"DelistingDate":"091/11/04","Company":"庚舊","Code":"1008"}]`)
	companies := []byte(`[
		{"公司代號":"1001","上市日期":"20160310"},
		{"公司代號":"1002","上市日期":"20170801"},
		{"公司代號":"1004","上市日期":"20230818"},
		{"公司代號":"1005","上市日期":"19950105"},
		{"公司代號":"1007","上市日期":"19900101"},
		{"公司代號":"1008","上市日期":"19951117"}]`)
	got, err := Periods(newlisting, delisted, companies)
	if err != nil {
		t.Fatal(err)
	}
	want := []Period{
		{Code: "1001", From: d("2016-03-10")},
		{Code: "1002", From: d("2017-08-01"), Transfer: true},
		// 代號重複使用：舊公司 2019 下市（上市日早於清單涵蓋範圍），新公司 2021 上市、2024 下市。
		{Code: "1003", To: d("2019-06-03")},
		{Code: "1003", From: d("2021-01-05"), To: d("2024-02-20")},
		// 1004 創新板：整檔排除。最近上市清單沒有日期的，用基本資料的上市日期。
		{Code: "1005", From: d("1995-01-05")},
		{Code: "1006", To: d("2012-09-17")},
		{Code: "1007", From: d("1990-01-01")},
		// 現存公司沿用了已下市的代號，基本資料的上市日期卻早於那次下市：現存這段從下市日算起。
		{Code: "1008", To: d("2002-11-04")},
		{Code: "1008", From: d("2002-11-04")},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got\n%+v\nwant\n%+v", got, want)
	}
}

func TestOn(t *testing.T) {
	ps := []Period{{Code: "1003", To: d("2019-06-03")}, {Code: "1003", From: d("2021-01-05"), To: d("2024-02-20")}}
	for _, c := range []struct {
		day  string
		want bool
	}{{"2019-06-02", true}, {"2019-06-03", false}, {"2021-01-04", false}, {"2021-01-05", true}, {"2024-02-20", false}} {
		if _, ok := On(ps, d(c.day)); ok != c.want {
			t.Errorf("%s: listed=%v, want %v", c.day, ok, c.want)
		}
	}
}

// 基本資料列為現存的公司，推導結果卻已下市：清單彼此矛盾，要報錯而不是默默算錯。
func TestCurrentCompanyMustBeListed(t *testing.T) {
	_, err := Periods(
		[]byte(`[{"Code":"1001","Company":"甲","ApprovedListingDate":"1050310","Note":""}]`),
		[]byte(`[{"DelistingDate":"110/01/04","Company":"甲","Code":"1001"}]`),
		[]byte(`[{"公司代號":"1001","上市日期":"20160310"}]`))
	if err == nil {
		t.Fatal("want an error for a current company with no open period")
	}
}
