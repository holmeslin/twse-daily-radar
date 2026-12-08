package backtest

// Known-answer tests: synthetic markets where we know what the engine must
// find. Seeds are fixed so CI is deterministic.

import (
	"math"
	"math/rand/v2"
	"reflect"
	"testing"

	"github.com/shopspring/decimal"
)

const (
	plantedDrift = 0.01 // per half-day step after a signal: about +1% per day
	plantedTrap  = 0.05 // overnight jump between signal close and next open
	holdDays     = 5
)

// synth builds a zero-drift random-walk market of n stocks over nd days.
// At planted events a volume spike appears at the close of day t, the price
// jumps overnight into day t+1 (the trap: only a look-ahead fill at the
// signal-day close could capture it), then drifts up for holdDays days from
// the open of t+1. An honest engine entering at the open of t+1 and exiting
// at the open of t+1+holdDays earns about holdDays% on top of the market.
func synth(seed uint64, n, nd int) Data {
	r := rand.New(rand.NewPCG(seed, 0))
	data := Data{Days: days(nd)}
	for s := 0; s < n; s++ {
		code := string(rune('A'+s/26)) + string(rune('A'+s%26))
		inc := make([]float64, 2*nd) // inc[2t]: overnight into day t, inc[2t+1]: intraday t
		for k := range inc {
			inc[k] = r.NormFloat64() * 0.01
		}
		spike := make([]bool, nd)
		for t := 25; t < nd-holdDays-2; t++ {
			if r.Float64() < 0.005 {
				spike[t] = true
				inc[2*(t+1)] += plantedTrap
				for k := 2*(t+1) + 1; k <= 2*(t+1+holdDays); k++ { // 2*holdDays steps: open t+1 to open t+1+holdDays
					inc[k] += plantedDrift / 2
				}
			}
		}
		price, prevClose := 50.0, 50.0
		for t := 0; t < nd; t++ {
			open := price * math.Exp(inc[2*t])
			close := open * math.Exp(inc[2*t+1])
			price = close
			vol := int64(1000)
			if spike[t] {
				vol = 10000
			}
			data.Bars = append(data.Bars, Bar{
				Date: day(t), Code: code,
				Open: decimal.NewFromFloat(open).Round(2), Close: decimal.NewFromFloat(close).Round(2),
				LimitUp: decimal.NewFromFloat(prevClose * 1.5).Round(2), LimitDown: decimal.NewFromFloat(prevClose * 0.5).Round(2),
				Volume: vol,
			})
			prevClose = close
		}
	}
	return data
}

// shuffleVolumes permutes each stock's volume series over time, keeping
// prices: spikes still happen, but no longer line up with the drift.
func shuffleVolumes(data Data, seed uint64) Data {
	r := rand.New(rand.NewPCG(seed, 1))
	out := data
	out.Bars = append([]Bar(nil), data.Bars...)
	byCode := map[string][]int{}
	var codes []string
	for i, b := range out.Bars {
		if byCode[b.Code] == nil {
			codes = append(codes, b.Code)
		}
		byCode[b.Code] = append(byCode[b.Code], i)
	}
	for _, c := range codes {
		idx := byCode[c]
		perm := r.Perm(len(idx))
		vols := make([]int64, len(idx))
		for j, i := range idx {
			vols[perm[j]] = out.Bars[i].Volume
		}
		for j, i := range idx {
			out.Bars[i].Volume = vols[j]
		}
	}
	return out
}

// volumeSpike buys when today's volume is at least 5x the 20-day average.
type volumeSpike struct{}

func (volumeSpike) Entries(v *View) ([]string, error) {
	var out []string
	t := v.Today()
	if t < 20 {
		return nil, nil
	}
	for _, code := range v.Codes() {
		today, err := v.Bar(code, t)
		if err != nil {
			return nil, err
		}
		var sum int64
		for k := t - 20; k < t; k++ {
			b, err := v.Bar(code, k)
			if err != nil {
				return nil, err
			}
			sum += b.Volume
		}
		if today.Volume*20 >= 5*sum {
			out = append(out, code)
		}
	}
	return out, nil
}

func (volumeSpike) Exit(*View, Position) (bool, error) { return false, nil }

// excess returns each trade's gross price return minus the equal-weight
// universe return over the same open-to-open window, and their mean and
// standard error. Gross, because net of costs is negative by construction.
func excess(t *testing.T, data Data, res Result) (mean, se float64, n int) {
	t.Helper()
	opens := map[string]map[int]float64{}
	dayIndex := map[int64]int{}
	for i, dt := range data.Days {
		dayIndex[dt.Unix()] = i
	}
	for _, b := range data.Bars {
		if opens[b.Code] == nil {
			opens[b.Code] = map[int]float64{}
		}
		opens[b.Code][dayIndex[b.Date.Unix()]] = b.Open.InexactFloat64()
	}
	var xs []float64
	for _, tr := range res.Trades {
		e, x := dayIndex[tr.EntryDate.Unix()], dayIndex[tr.ExitDate.Unix()]
		gross := tr.ExitPrice.InexactFloat64()/tr.EntryPrice.InexactFloat64() - 1
		var sum float64
		for _, o := range opens {
			sum += o[x]/o[e] - 1
		}
		xs = append(xs, gross-sum/float64(len(opens)))
	}
	n = len(xs)
	for _, x := range xs {
		mean += x
	}
	mean /= float64(n)
	var ss float64
	for _, x := range xs {
		ss += (x - mean) * (x - mean)
	}
	se = math.Sqrt(ss/float64(n-1)) / math.Sqrt(float64(n))
	return mean, se, n
}

func knownAnswerConfig() Config {
	c := DefaultConfig()
	c.MaxHold = holdDays
	return c
}

// The engine must find the planted signal, and only the part an honest
// next-open fill can capture: about holdDays% above the market, not the
// extra plantedTrap that a same-close fill would add.
func TestKnownAnswerPlantedSignalIsFound(t *testing.T) {
	data := synth(1, 100, 600)
	mean, se, n := excess(t, data, mustRun(t, data, volumeSpike{}, knownAnswerConfig()))
	t.Logf("planted: trades=%d mean excess=%.4f se=%.4f", n, mean, se)
	want := float64(holdDays) * plantedDrift
	if n < 100 || math.Abs(mean-want) > 0.015 || mean < 5*se {
		t.Fatalf("mean excess %.4f (se %.4f, n %d), want about %.2f", mean, se, n, want)
	}
}

// Shuffling the signal column destroys its link to future returns, so the
// gross excess return must be indistinguishable from zero.
func TestKnownAnswerShuffledSignalEarnsNothing(t *testing.T) {
	data := shuffleVolumes(synth(1, 100, 600), 2)
	mean, se, n := excess(t, data, mustRun(t, data, volumeSpike{}, knownAnswerConfig()))
	t.Logf("shuffled: trades=%d mean excess=%.4f se=%.4f", n, mean, se)
	if n < 100 || math.Abs(mean) > 3*se || math.Abs(mean) > 0.01 {
		t.Fatalf("mean excess %.4f (se %.4f, n %d), want indistinguishable from 0", mean, se, n)
	}
}

// Same snapshot, same version, same output.
func TestRunIsDeterministic(t *testing.T) {
	data := synth(3, 30, 200)
	a := mustRun(t, data, volumeSpike{}, knownAnswerConfig())
	b := mustRun(t, data, volumeSpike{}, knownAnswerConfig())
	if !reflect.DeepEqual(a, b) {
		t.Fatal("two runs on the same data differ")
	}
}
