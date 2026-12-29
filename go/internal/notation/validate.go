package notation

import (
	"fmt"
	"math/big"
	"reflect"
	"strings"
)

// Issue — нарушение музыкальных правил. Bar и Staff считаются с нуля.
type Issue struct {
	Bar, Staff int
	Rule       string
	Detail     string
}

func (i Issue) String() string {
	return fmt.Sprintf("такт %d, стан %d: %s %s", i.Bar+1, i.Staff+1, i.Rule, i.Detail)
}

// Правила валидатора.
const (
	RuleVoice = "голос"       // самый длинный голос стана короче такта
	RuleTime  = "размер"      // такт не равен размеру
	RuleFree  = "без размера" // размер напечатан, но такты ему не следуют: распев или сбой чтения
	RuleText  = "слог"        // слог под паузой
	RuleRange = "диапазон"    // поющий голос вне человеческого диапазона
	RuleLoop  = "повтор"      // одни и те же такты со словами много раз подряд
)

const (
	loopBars    = 4
	lowestSung  = 1*7 + 4 // соль контроктавы: октависты
	highestSung = 6*7 + 3 // фа третьей октавы
)

// Validate проверяет такты. Замечание означает подозрение, а не ошибку: композиторы нарушают правила.
// И наоборот, верная длительность не доказывает, что высота прочитана правильно.
func (s *Score) Validate() []Issue {
	var out []Issue
	times := make([]string, len(s.Staves))
	sung := make([]bool, len(s.Staves))
	for _, b := range s.Bars {
		for i := range b.Staves {
			for _, v := range b.Staves[i].Voices {
				for _, e := range v {
					sung[i] = sung[i] || len(e.Lyrics) > 0
				}
			}
		}
	}
	lengths := make([]*big.Rat, len(s.Bars))
	meters := make([]string, len(s.Bars))
	for n := range s.Bars {
		b := &s.Bars[n]
		time := ""
		for i := range b.Staves {
			if t := b.Staves[i].Time; t != "" {
				times[i] = t
			}
			if times[i] != "" {
				time = times[i]
			}
		}
		meters[n], lengths[n] = time, b.Length(time)
		add := func(staff int, rule, format string, args ...any) {
			out = append(out, Issue{n, staff, rule, fmt.Sprintf(format, args...)})
		}
		for i := range b.Staves {
			// Второй голос часто записан не с начала такта или не до конца, поэтому меряется стан целиком.
			longest, whole := new(big.Rat), false
			for _, v := range b.Staves[i].Voices {
				sum, full := v.Length()
				whole = whole || full
				if sum.Cmp(longest) > 0 {
					longest = sum
				}
				for _, e := range v {
					if len(e.Lyrics) > 0 && e.Kind != KindNote {
						add(i, RuleText, "%q", e.Lyrics[0].Text)
					}
					for _, h := range e.Heads {
						if p := h.Octave*7 + strings.IndexByte(steps, h.Step); sung[i] && len(e.Lyrics) > 0 && (p < lowestSung || p > highestSung) {
							add(i, RuleRange, "%c%d", h.Step, h.Octave)
						}
					}
				}
			}
			if longest.Sign() > 0 && !whole && longest.Cmp(lengths[n]) < 0 {
				add(i, RuleVoice, "%s вместо %s", longest.RatString(), lengths[n].RatString())
			}
		}
		if n >= loopBars-1 && b.hasText() {
			same := true
			for k := 1; k < loopBars && same; k++ {
				same = reflect.DeepEqual(s.Bars[n-k].Staves, b.Staves)
			}
			if same {
				add(0, RuleLoop, "%d раз подряд", loopBars)
			}
		}
	}
	return append(out, s.checkTimes(meters, lengths)...)
}

// checkTimes сверяет такты с размером на каждом участке между его сменами. Если размеру не следует
// больше четверти участка, это одно замечание на участок, а не по одному на такт.
func (s *Score) checkTimes(meters []string, lengths []*big.Rat) []Issue {
	var out []Issue
	for from := 0; from < len(s.Bars); {
		to := from + 1
		for to < len(s.Bars) && meters[to] == meters[from] {
			to++
		}
		if m := meters[from]; m != "" && m != "senza" {
			want := TimeLength(m)
			var bad []Issue
			for n := from; n < to; n++ {
				if c := lengths[n].Cmp(want); c > 0 || c < 0 && !s.shortAllowed(n, lengths, want) {
					bad = append(bad, Issue{n, 0, RuleTime, lengths[n].RatString() + " вместо " + want.RatString()})
				}
			}
			if to-from >= 4 && len(bad)*4 > to-from {
				bad = []Issue{{from, 0, RuleFree, fmt.Sprintf("%s: %d из %d тактов", m, len(bad), to-from)}}
			}
			out = append(out, bad...)
		}
		from = to
	}
	return out
}

// shortAllowed: неполный такт законен в начале и конце пьесы и там, где такт разрезан
// репризой или двойной чертой: тогда две половины вместе дают размер.
func (s *Score) shortAllowed(n int, lengths []*big.Rat, want *big.Rat) bool {
	if n == 0 || n == len(s.Bars)-1 {
		return true
	}
	if new(big.Rat).Add(lengths[n], lengths[n+1]).Cmp(want) == 0 || new(big.Rat).Add(lengths[n], lengths[n-1]).Cmp(want) == 0 {
		return true
	}
	// Затакт новой части или последний такт перед двойной чертой.
	return s.Bars[n].Line != "|regular" || s.Bars[n-1].Line != "|regular" || s.Bars[n].RepeatStart
}

func (b *Bar) hasText() bool {
	for _, s := range b.Staves {
		for _, v := range s.Voices {
			for _, e := range v {
				if len(e.Lyrics) > 0 {
					return true
				}
			}
		}
	}
	return false
}
