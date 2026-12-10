package rawstore

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUpdateStatus(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status", "sources.json") // 上層目錄尚不存在
	at1 := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)
	at2, at3 := at1.Add(time.Hour), at1.Add(2*time.Hour)

	// 另一個來源先寫一筆，後面三次更新都不能動到它。
	if err := UpdateStatus(path, "src_other", at1, true, true, ""); err != nil {
		t.Fatal(err)
	}
	// 第一次：成功且有變，LastSuccess 與 LastChange 都是 at1。
	if err := UpdateStatus(path, "src_a", at1, true, true, ""); err != nil {
		t.Fatal(err)
	}
	// 第二次：成功但沒變，LastSuccess 前進，LastChange 留在 at1。
	if err := UpdateStatus(path, "src_a", at2, true, false, ""); err != nil {
		t.Fatal(err)
	}
	st, err := ReadStatus(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := st["src_a"]; !got.LastAttempt.Equal(at2) || !got.LastSuccess.Equal(at2) || !got.LastChange.Equal(at1) || got.LastError != "" {
		t.Fatalf("成功未變動：%+v", got)
	}
	// 第三次：失敗，只動 LastAttempt 與 LastError。
	if err := UpdateStatus(path, "src_a", at3, false, false, "timeout"); err != nil {
		t.Fatal(err)
	}
	if st, err = ReadStatus(path); err != nil {
		t.Fatal(err)
	}
	if got := st["src_a"]; !got.LastAttempt.Equal(at3) || !got.LastSuccess.Equal(at2) || !got.LastChange.Equal(at1) || got.LastError != "timeout" {
		t.Fatalf("失敗後：%+v", got)
	}
	if got := st["src_other"]; !got.LastSuccess.Equal(at1) || !got.LastChange.Equal(at1) {
		t.Fatalf("其他來源被動到：%+v", got)
	}
	// 再成功一次要清掉 LastError。
	if err := UpdateStatus(path, "src_a", at3.Add(time.Hour), true, false, ""); err != nil {
		t.Fatal(err)
	}
	if st, err = ReadStatus(path); err != nil {
		t.Fatal(err)
	}
	if st["src_a"].LastError != "" {
		t.Fatalf("成功後 LastError 沒清空：%+v", st["src_a"])
	}
	// 暫存檔改名後不該殘留。
	if es, _ := os.ReadDir(filepath.Dir(path)); len(es) != 1 {
		t.Fatalf("目錄內檔案數 = %d，預期 1", len(es))
	}
}

func TestReadStatusMissingFile(t *testing.T) {
	st, err := ReadStatus(filepath.Join(t.TempDir(), "none.json"))
	if err != nil || st == nil || len(st) != 0 {
		t.Fatalf("st=%v err=%v，預期空 map 且無錯誤", st, err)
	}
}
