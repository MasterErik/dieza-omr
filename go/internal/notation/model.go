// Package notation — язык нот движка: партитура ↔ токены, которые читает и пишет модель.
//
// Токены описывают напечатанное, а не звучащее: место головки на стане и написанный знак.
// Высоту с учётом ключа, тональности, знаков такта и октавной линии вычисляет Decode.
package notation

import (
	"math/big"
	"sort"
)

// Score — партитура по тактам.
type Score struct {
	Staves []StaffInfo
	Bars   []Bar
	// Losses — конструкции источника, которых нет в языке токенов: название → сколько раз.
	Losses map[string]int
}

// StaffInfo — стан партитуры; Braced — следующий стан той же партии (левая рука фортепиано).
type StaffInfo struct {
	Name   string
	Braced bool
}

// Bar — один такт всех станов.
type Bar struct {
	Number      string
	Implicit    bool
	RepeatStart bool
	Ending      string // текст вольты, начинающейся в этом такте
	EndingStop  bool
	Line        string // токен правой черты
	Fermata     bool   // фермата над правой чертой
	Staves      []StaffBar
}

// StaffBar — такт одного стана. Пустые Clef, Key, Time — без изменений.
type StaffBar struct {
	Clef, Key, Time string
	Voices          []Voice
}

// Voice — голос: события подряд, между которыми нет пропусков.
type Voice []Event

// Event — нота, аккорд, пауза, невидимый пропуск или хвост (KindEnd) со знаками после последней ноты.
type Event struct {
	Kind   Kind
	Before []Mark // смена ключа, динамика, слова — всё, что стоит перед событием
	Heads  []Head
	Type   string // токен длительности
	Dots   int
	Tuplet string // токен t<a>:<b> или пусто
	Grace  string // токен форшлага или пусто
	Marks  []string
	Lyrics []Lyric
}

// Kind — вид события.
type Kind uint8

// Виды событий.
const (
	KindNote Kind = iota
	KindRest
	KindBarRest // пауза на весь такт
	KindSpace   // место без знака
	KindEnd
)

// Mark — знак вне нот: токен и, если он текстовый, текст.
type Mark struct{ Token, Text string }

// Head — головка ноты. Step и Octave — звучащая высота.
type Head struct {
	Step       byte
	Octave     int
	Alter      int
	Accidental string // токен написанного знака
	Shift      int    // головка на соседнем стане: -1 выше, +1 ниже
	Shape      string // токен необычной головки
	Tie        bool   // залигована со следующей
	pos        int    // место на стане, пока высота не вычислена
}

// Lyric — слог под нотой.
type Lyric struct {
	Verse  int
	Text   string
	Hyphen bool // слово продолжается
	Extend bool // черта продления
}

func (s *Score) lose(what string) {
	if s.Losses == nil {
		s.Losses = map[string]int{}
	}
	s.Losses[what]++
}

// LossList — потери по убыванию числа.
func LossList(l map[string]int) []string {
	keys := make([]string, 0, len(l))
	for k := range l {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(a, b int) bool {
		if l[keys[a]] != l[keys[b]] {
			return l[keys[a]] > l[keys[b]]
		}
		return keys[a] < keys[b]
	})
	return keys
}

// Length — длительность события в целых нотах; форшлаг и хвост времени не занимают.
// Для паузы на весь такт длительность задаёт такт, поэтому здесь 0.
func (e *Event) Length() *big.Rat {
	if e.Grace != "" || e.Kind == KindEnd || e.Kind == KindBarRest {
		return new(big.Rat)
	}
	return duration(e.Type, e.Dots, e.Tuplet)
}

func duration(typ string, dots int, tuplet string) *big.Rat {
	base, ok := typeLength[typ]
	if !ok {
		return new(big.Rat)
	}
	total, part := new(big.Rat).Set(base), new(big.Rat).Set(base)
	for range dots {
		part.Quo(part, big.NewRat(2, 1))
		total.Add(total, part)
	}
	if r, ok := tupletRatio[tuplet]; ok {
		total.Mul(total, r)
	}
	return total
}

// Length — сумма длительностей голоса; full сообщает, что в голосе есть пауза на весь такт.
func (v Voice) Length() (sum *big.Rat, full bool) {
	sum = new(big.Rat)
	for i := range v {
		full = full || v[i].Kind == KindBarRest
		sum.Add(sum, v[i].Length())
	}
	return sum, full
}

// Length — длина такта: самый длинный голос, а если везде паузы на такт — размер.
func (b *Bar) Length(time string) *big.Rat {
	best := new(big.Rat)
	for _, s := range b.Staves {
		for _, v := range s.Voices {
			if sum, _ := v.Length(); sum.Cmp(best) > 0 {
				best = sum
			}
		}
	}
	if best.Sign() == 0 {
		return TimeLength(time)
	}
	return best
}
