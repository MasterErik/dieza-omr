// Package readerdata готовит учебный набор модели чтения: токены по тактам, поиск повторов
// одного произведения в разных файлах и деление на train и val.
package readerdata

import (
	"hash/fnv"
	"math/big"
	"slices"
	"strconv"

	"dieza-omr/internal/notation"
)

// Bar — такт в двух видах: внутри отрезка и первым на системе, где ключ и тональность напечатаны всегда.
type Bar struct {
	Tokens  []string `json:"t"`
	Opening []string `json:"o"`
}

// Bars кодирует такты по одному. Отрезок тактов [i, j) — это Opening первого и Tokens остальных.
func Bars(s *notation.Score) []Bar {
	st := notation.NewState(len(s.Staves))
	out := make([]Bar, len(s.Bars))
	for i := range s.Bars {
		out[i].Opening = s.Encode(i, i+1, st.Clone())
		out[i].Tokens = s.EncodeInner(i, st)
	}
	return out
}

// shingle — сколько подряд идущих мелодических шагов образуют отпечаток.
const shingle = 10

// Print — отпечаток музыки: мелодические шаги с длительностями по каждому стану. Не зависит
// от тональности, разбивки на такты, имён партий и слов.
type Print map[uint64]struct{}

// Fingerprint собирает отпечаток партитуры.
func Fingerprint(s *notation.Score) Print {
	p := Print{}
	for staff := range s.Staves {
		var steps []string
		last, held := 0, new(big.Rat)
		started := false
		flush := func(next int) {
			if started {
				steps = append(steps, strconv.Itoa(next-last)+":"+held.RatString())
			}
			last, started = next, true
			held = new(big.Rat)
		}
		for _, b := range s.Bars {
			if len(b.Staves[staff].Voices) == 0 {
				continue
			}
			for _, e := range b.Staves[staff].Voices[0] {
				if e.Kind == notation.KindNote && e.Grace == "" {
					top := 0
					for _, h := range e.Heads {
						top = max(top, h.Semitone())
					}
					flush(top)
				}
				held.Add(held, e.Length())
			}
		}
		for i := 0; i+shingle <= len(steps); i++ {
			if len(unique(steps[i:i+shingle])) < 4 {
				continue // речитатив на одной ноте одинаков у всех
			}
			h := fnv.New64a()
			for _, s := range steps[i : i+shingle] {
				h.Write([]byte(s + " ")) // hash.Hash не возвращает ошибок
			}
			p[h.Sum64()] = struct{}{}
		}
	}
	return p
}

func unique(s []string) []string {
	c := slices.Clone(s)
	slices.Sort(c)
	return slices.Compact(c)
}

// Inside — доля отпечатка p, которая есть и в q.
func (p Print) Inside(q Print) float64 {
	if len(p) == 0 {
		return 0
	}
	n := 0
	for h := range p {
		if _, ok := q[h]; ok {
			n++
		}
	}
	return float64(n) / float64(len(p))
}

// Item — файл-кандидат.
type Item struct {
	ID    string
	Print Print
}

// Решения о файле.
const (
	Train     = "train"
	Val       = "val"
	Duplicate = "duplicate" // целиком содержится в другом файле набора
	Closed    = "closed"    // произведение закрытого теста: в обучение не идёт
)

const (
	sameShare    = 0.9 // почти весь файл есть в другом: повтор
	relatedShare = 0.2 // общая музыка: в train и val врозь нельзя
	testShare    = 0.1 // к закрытому тесту строже: лучше потерять файл, чем подсмотреть ответ
)

// Split решает судьбу каждого файла. val — доля произведений для проверки во время обучения.
func Split(items []Item, closed []Print, val float64) []string {
	out := make([]string, len(items))
	order := make([]int, len(items))
	for i := range order {
		order[i] = i
	}
	// Большие файлы раньше: повтором считается меньший.
	slices.SortStableFunc(order, func(a, b int) int { return len(items[b].Print) - len(items[a].Print) })
	// отпечаток → оставленные файлы, где он есть. Почти все отпечатки встречаются один раз,
	// поэтому первый файл лежит отдельно: на десятках тысяч произведений это вдвое меньше памяти.
	first, more := map[uint64]int32{}, map[uint64][]int32{}
	group := make([]int, len(items))
	for i := range group {
		group[i] = i
	}
	root := func(i int) int {
		for group[i] != i {
			i = group[i]
		}
		return i
	}
	for _, i := range order {
		p := items[i].Print
		if slices.ContainsFunc(closed, func(c Print) bool { return p.Inside(c) >= testShare || c.Inside(p) >= testShare }) {
			out[i] = Closed
			continue
		}
		common := map[int]int{}
		for h := range p {
			if j, ok := first[h]; ok {
				common[int(j)]++
			}
			for _, j := range more[h] {
				common[int(j)]++
			}
		}
		for _, n := range common {
			if float64(n)/float64(len(p)) >= sameShare {
				out[i] = Duplicate
			}
		}
		if out[i] == Duplicate {
			continue
		}
		for j, n := range common {
			if float64(n)/float64(len(p)) >= relatedShare {
				a, b := root(i), root(j)
				group[max(a, b)] = min(a, b)
			}
		}
		for h := range p {
			if _, ok := first[h]; ok {
				more[h] = append(more[h], int32(i))
			} else {
				first[h] = int32(i)
			}
		}
	}
	for i := range items {
		if out[i] != "" {
			continue
		}
		h := fnv.New32a()
		h.Write([]byte(items[root(i)].ID))
		if out[i] = Train; float64(h.Sum32()%1000) < val*1000 {
			out[i] = Val
		}
	}
	return out
}
