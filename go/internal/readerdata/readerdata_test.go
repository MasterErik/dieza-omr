package readerdata

import (
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"dieza-omr/internal/notation"
)

// tune — случайная мелодия; shift сдвигает её по стану, не меняя рисунка в пределах октав.
func tune(t *testing.T, seed int64, bars, octave int) *notation.Score {
	t.Helper()
	r := rand.New(rand.NewSource(seed))
	var b strings.Builder
	for i := range bars {
		b.WriteString("M S ")
		if i == 0 {
			b.WriteString("cG2 k1 tn4 td4 ")
		}
		b.WriteString("V ")
		for range 4 {
			fmt.Fprintf(&b, "n p%d dquarter ", r.Intn(7)-3+7*octave)
		}
		b.WriteString("|regular ")
	}
	s, _, err := notation.Decode(strings.Fields(b.String()), nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestBarsAssembleIntoAnySegment(t *testing.T) {
	s := tune(t, 1, 6, 0)
	bars := Bars(s)
	if got := strings.Join(bars[2].Opening, " "); !strings.HasPrefix(got, "M S cG2 k1 V n") {
		t.Errorf("начало системы: %s", got)
	}
	if got := strings.Join(bars[2].Tokens, " "); !strings.HasPrefix(got, "M S V n") {
		t.Errorf("внутри системы: %s", got)
	}
	st := notation.NewState(1)
	s.Encode(0, 2, st)
	want := s.Encode(2, 5, st)
	got := append(append(append([]string{}, bars[2].Opening...), bars[3].Tokens...), bars[4].Tokens...)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("\n%v\n%v", got, want)
	}
}

func TestSplit(t *testing.T) {
	whole := tune(t, 1, 40, 0)
	part := *whole
	part.Bars = whole.Bars[:20]
	secret := tune(t, 2, 40, 0)
	items := []Item{
		{"song", Fingerprint(&part)},
		{"collection", Fingerprint(whole)},
		{"octave higher", Fingerprint(tune(t, 1, 40, 1))},
		{"closed test copy", Fingerprint(secret)},
	}
	for i := range 40 {
		items = append(items, Item{fmt.Sprint("other", i), Fingerprint(tune(t, int64(100+i), 30, 0))})
	}
	got := Split(items, []Print{Fingerprint(secret)}, 0.25)
	if got[0] != Duplicate || got[1] == Duplicate || got[2] != Duplicate || got[3] != Closed {
		t.Errorf("%v", got[:4])
	}
	count := map[string]int{}
	for _, s := range got[4:] {
		count[s]++
	}
	if count[Train]+count[Val] != 40 || count[Val] < 4 || count[Val] > 18 {
		t.Errorf("%v", count)
	}
	if again := Split(items, []Print{Fingerprint(secret)}, 0.25); !reflect.DeepEqual(again, got) {
		t.Error("деление должно повторяться")
	}
}

// Файлы с общей музыкой не расходятся по train и val.
func TestSplitKeepsRelatedTogether(t *testing.T) {
	for seed := range int64(30) {
		a, b := tune(t, seed, 40, 0), tune(t, seed, 20, 0)
		b.Bars = append(b.Bars, tune(t, 1000+seed, 20, 0).Bars...)
		got := Split([]Item{{fmt.Sprint("a", seed), Fingerprint(a)}, {fmt.Sprint("b", seed), Fingerprint(b)}}, nil, 0.5)
		if got[0] != got[1] {
			t.Fatalf("seed %d: %v", seed, got)
		}
	}
}

func TestEmptyPrint(t *testing.T) {
	if (Print{}).Inside(Print{1: {}}) != 0 {
		t.Error("пустой отпечаток ни на что не похож")
	}
}
