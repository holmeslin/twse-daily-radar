package rawstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// SourceStatus 記錄單一來源最近一次的抓取結果。
// LastSuccess 是最後一次成功擷取，LastChange 是最後一次抓到新內容；
// 兩者拉開，代表來源還活著但官方沒更新。LastError 只放狀態碼、大小與雜湊這類訊息，不放回應內容。
type SourceStatus struct {
	LastAttempt time.Time `json:"last_attempt"`
	LastSuccess time.Time `json:"last_success"`
	LastChange  time.Time `json:"last_change"`
	LastError   string    `json:"last_error"`
}

// ReadStatus 讀出各來源的狀態；檔案不存在時回傳空 map。
func ReadStatus(path string) (map[string]SourceStatus, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]SourceStatus{}, nil
	}
	if err != nil {
		return nil, err
	}
	st := map[string]SourceStatus{}
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return st, nil
}

// UpdateStatus 讀入狀態檔、只改 source 這一筆、再寫回。
// 成功時更新 LastSuccess（changed 時一併更新 LastChange）並清空 LastError；
// 失敗時只更新 LastAttempt 與 LastError。先寫暫存檔再改名，中途失敗不會留下半個檔案。
func UpdateStatus(path, source string, at time.Time, ok, changed bool, errMsg string) error {
	st, err := ReadStatus(path)
	if err != nil {
		return err
	}
	s := st[source]
	s.LastAttempt = at.UTC()
	if ok {
		s.LastSuccess = at.UTC()
		if changed {
			s.LastChange = at.UTC()
		}
		s.LastError = ""
	} else {
		s.LastError = errMsg
	}
	st[source] = s

	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
