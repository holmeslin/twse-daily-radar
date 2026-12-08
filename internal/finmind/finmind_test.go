package finmind

import (
	"errors"
	"testing"
)

func TestURLIsDeterministicAndOmitsEmptyParams(t *testing.T) {
	got := URL("TaiwanStockPrice", "", "2026-12-01", "2026-12-01")
	want := Base + "?dataset=TaiwanStockPrice&end_date=2026-12-01&start_date=2026-12-01"
	if got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
}

func TestValidateAcceptsOnlySuccessEnvelopes(t *testing.T) {
	if n, err := Validate([]byte(`{"msg":"success","status":200,"data":[{},{}]}`)); err != nil || n != 2 {
		t.Fatalf("success envelope: n=%d err=%v", n, err)
	}
	for _, body := range []string{
		`{"msg":"Requests reach the upper limit","status":402}`,
		`{"msg":"success","status":200}`,
		`<html>maintenance</html>`,
		`[]`,
	} {
		if _, err := Validate([]byte(body)); err == nil {
			t.Errorf("Validate(%s) accepted a failed response", body)
		}
	}
}

func TestValidateFlagsRateLimit(t *testing.T) {
	_, err := Validate([]byte(`{"msg":"Requests reach the upper limit","status":402}`))
	if !errors.Is(err, ErrRateLimit) {
		t.Fatalf("err = %v, want ErrRateLimit", err)
	}
	if _, err := Validate([]byte(`{"msg":"bad","status":400}`)); errors.Is(err, ErrRateLimit) {
		t.Fatal("a 400 is not a rate limit")
	}
}
