package notation

import (
	"math/big"
	"sort"
	"strconv"
	"strings"
)

// State — то, что действует на начало такта и не всегда напечатано на этой системе.
type State struct {
	Clef, Key, Time []string
	Ottava          []int
	ties            []map[slot]int // залигованные через черту ноты: место → знак
}

type slot struct {
	step   byte
	octave int
}

// NewState — состояние начала партитуры.
func NewState(staves int) *State {
	st := &State{Clef: make([]string, staves), Key: make([]string, staves), Time: make([]string, staves),
		Ottava: make([]int, staves), ties: make([]map[slot]int, staves)}
	for i := range staves {
		st.Clef[i], st.Key[i], st.ties[i] = "cG2", "k0", map[slot]int{}
	}
	return st
}

// headRef — головка с местом в партитуре: стан, где она напечатана, начало и порядок внутри начала.
type headRef struct {
	staff int
	onset *big.Rat
	grace bool
	order int
	head  *Head
}

// walk обходит такт: применяет смены ключа и октавные линии и вызывает f для каждой головки
// в порядке чтения. clef и ottava — действующие для этой головки. По окончании st описывает конец такта.
func (b *Bar) walk(st *State, f func(h headRef, clef string, ottava int)) {
	type change struct {
		staff int
		onset *big.Rat
		token string
	}
	var changes []change
	var heads []headRef
	for s := range b.Staves {
		sb := &b.Staves[s]
		if sb.Clef != "" {
			st.Clef[s] = sb.Clef
		}
		if sb.Key != "" {
			st.Key[s] = sb.Key
		}
		if sb.Time != "" {
			st.Time[s] = sb.Time
		}
		for _, v := range sb.Voices {
			now := new(big.Rat)
			for i := range v {
				e := &v[i]
				for _, m := range e.Before {
					if c := class[index[m.Token]]; c == clClef || strings.HasPrefix(m.Token, "ott") {
						changes = append(changes, change{s, new(big.Rat).Set(now), m.Token})
					}
				}
				for h := range e.Heads {
					staff := min(max(s+e.Heads[h].Shift, 0), len(b.Staves)-1)
					heads = append(heads, headRef{staff, new(big.Rat).Set(now), e.Grace != "", len(heads), &e.Heads[h]})
				}
				now.Add(now, e.Length())
			}
		}
	}
	sort.SliceStable(changes, func(i, j int) bool { return changes[i].onset.Cmp(changes[j].onset) < 0 })
	sort.SliceStable(heads, func(i, j int) bool {
		if c := heads[i].onset.Cmp(heads[j].onset); c != 0 {
			return c < 0
		}
		return heads[i].grace && !heads[j].grace
	})
	apply := func(until *big.Rat) {
		for len(changes) > 0 && (until == nil || changes[0].onset.Cmp(until) <= 0) {
			if c := changes[0]; strings.HasPrefix(c.token, "ott") {
				st.Ottava[c.staff] = ottavas[c.token]
			} else {
				st.Clef[c.staff] = c.token
			}
			changes = changes[1:]
		}
	}
	for _, h := range heads {
		apply(h.onset)
		f(h, st.Clef[h.staff], st.Ottava[h.staff])
	}
	apply(nil)
}

const steps = "CDEFGAB"

// Semitone — звучащая высота в полутонах, до первой октавы = 60.
func (h *Head) Semitone() int {
	return (h.Octave+1)*12 + [7]int{0, 2, 4, 5, 7, 9, 11}[max(strings.IndexByte(steps, h.Step), 0)] + h.Alter
}

// clefMiddle — номер ступени (октава*7 + ступень) на средней линии.
func clefMiddle(clef string) int {
	name, shift := strings.TrimPrefix(clef, "c"), 0
	if i := strings.IndexAny(name, "+-"); i > 0 {
		shift, _ = strconv.Atoi(name[i:]) // токен из таблицы clefs, число всегда верное
		name = name[:i]
	}
	if len(name) != 2 {
		return 4*7 + 6 // ударный ключ и табулатура читаются как скрипичный
	}
	note := map[byte]int{'G': 4*7 + 4, 'F': 3*7 + 3, 'C': 4 * 7}[name[0]]
	return note + 2*(3-int(name[1]-'0')) + 7*shift
}

func position(h *Head, clef string, ottava int) int {
	return h.Octave*7 + strings.IndexByte(steps, h.Step) - 7*ottava - clefMiddle(clef)
}

func keyAlter(key string, step byte) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(key, "k")) // токен из словаря
	if i := strings.IndexByte("FCGDAEB", step); n > i {
		return 1
	}
	if i := strings.IndexByte("BEADGCF", step); -n > i {
		return -1
	}
	return 0
}

// pitches проходит такт и сообщает для каждой головки знак, который следует из напечатанного.
func (b *Bar) pitches(st *State, f func(h headRef, clef string, ottava, alter int)) {
	written := make([]map[slot]int, len(b.Staves))
	for i := range written {
		written[i] = map[slot]int{}
	}
	b.walk(st, func(h headRef, clef string, ottava int) {
		at := slot{h.head.Step, h.head.Octave - ottava}
		alter := keyAlter(st.Key[h.staff], h.head.Step)
		if a, ok := written[h.staff][at]; ok {
			alter = a
		}
		if a, ok := st.ties[h.staff][at]; ok {
			alter = a
			delete(st.ties[h.staff], at)
		}
		if a := h.head.Accidental; a != "" {
			alter = accidentals[a[1:]]
			written[h.staff][at] = alter
		}
		f(h, clef, ottava, alter)
		if h.head.Tie {
			st.ties[h.staff][at] = alter
		}
	})
}

// Encode переводит такты [from, to) в токены. Ключ и тональность в начале отрезка пишутся всегда:
// они напечатаны в начале каждой системы. st — состояние перед from; после вызова — перед to.
func (s *Score) Encode(from, to int, st *State) []string {
	return s.encode(from, to, st, true)
}

// EncodeInner кодирует один такт так, как он выглядит внутри системы: без повтора ключа и тональности.
func (s *Score) EncodeInner(i int, st *State) []string { return s.encode(i, i+1, st, false) }

func (s *Score) encode(from, to int, st *State, opening bool) []string {
	var out []string
	for i := from; i < to; i++ {
		bar := &s.Bars[i]
		clef, key := append([]string(nil), st.Clef...), append([]string(nil), st.Key...)
		pos := map[*Head]string{}
		bar.pitches(st, func(h headRef, clef string, ottava, alter int) {
			p := position(h.head, clef, ottava)
			if p < -maxPos || p > maxPos {
				s.lose("нота слишком далеко от стана")
				p = min(max(p, -maxPos), maxPos)
			}
			pos[h.head] = "p" + strconv.Itoa(p)
			if alter != h.head.Alter {
				s.lose("знак альтерации не напечатан")
			}
		})
		out = append(out, tokBar)
		if bar.RepeatStart {
			out = append(out, tokRepeat)
		}
		if bar.Ending != "" {
			out = append(append(append(out, tokEnding), spellText(bar.Ending)...), tokText)
		}
		for j := range bar.Staves {
			sb := bar.Staves[j]
			if opening && i == from {
				if sb.Clef == "" {
					sb.Clef = clef[j]
				}
				if sb.Key == "" {
					sb.Key = key[j]
				}
			}
			out = sb.encode(out, s.Staves[j].Braced, pos)
		}
		if bar.EndingStop {
			out = append(out, tokEndingStop)
		}
		if bar.Fermata {
			out = append(out, tokBarFerm)
		}
		out = append(out, bar.Line)
	}
	return out
}

func spellText(t string) []string {
	out := make([]string, 0, len(t))
	for _, r := range t {
		out = append(out, "'"+string(r))
	}
	return out
}

func (sb *StaffBar) encode(out []string, braced bool, pos map[*Head]string) []string {
	if braced {
		out = append(out, tokBrace)
	} else {
		out = append(out, tokStaff)
	}
	for _, t := range []string{sb.Clef, sb.Key} {
		if t != "" {
			out = append(out, t)
		}
	}
	if sb.Time != "" {
		out = append(out, timeTokens(sb.Time)...)
	}
	for _, v := range sb.Voices {
		out = append(out, tokVoice)
		for i := range v {
			out = v[i].encode(out, pos)
		}
	}
	return out
}

func (e *Event) encode(out []string, pos map[*Head]string) []string {
	for _, m := range e.Before {
		out = append(out, m.Token)
		text := m.Text
		if m.Token == tokMetro {
			var unit string
			unit, text, _ = strings.Cut(text, "=")
			name := strings.TrimRight(unit, ".")
			out = append(out, name)
			for range len(unit) - len(name) {
				out = append(out, tokDot)
			}
		} else if class[index[m.Token]] != clTextMark {
			continue
		}
		out = append(append(out, spellText(text)...), tokText)
	}
	out = append(out, map[Kind]string{KindNote: tokNote, KindRest: tokRest, KindBarRest: tokBarRest, KindSpace: tokSpace, KindEnd: tokTail}[e.Kind])
	if e.Kind == KindEnd {
		return out
	}
	if e.Grace != "" {
		out = append(out, e.Grace)
	}
	// Головки снизу вверх, как их видно; порядок в файле значения не имеет.
	heads := make([]*Head, len(e.Heads))
	for i := range e.Heads {
		heads[i] = &e.Heads[i]
	}
	sort.SliceStable(heads, func(a, b int) bool {
		if heads[a].Shift != heads[b].Shift {
			return heads[a].Shift > heads[b].Shift
		}
		pa, _ := strconv.Atoi(pos[heads[a]][1:]) // строка собрана в Encode из числа
		pb, _ := strconv.Atoi(pos[heads[b]][1:])
		return pa < pb
	})
	for _, h := range heads {
		if h.Shift < 0 {
			out = append(out, tokUp)
		} else if h.Shift > 0 {
			out = append(out, tokDown)
		}
		for _, t := range []string{h.Accidental, h.Shape} {
			if t != "" {
				out = append(out, t)
			}
		}
		out = append(out, pos[h])
		if h.Tie {
			out = append(out, tokTie)
		}
	}
	if e.Kind != KindBarRest {
		out = append(out, e.Type)
		for range e.Dots {
			out = append(out, tokDot)
		}
		if e.Tuplet != "" {
			out = append(out, e.Tuplet)
		}
	}
	out = append(out, e.Marks...)
	for _, l := range e.Lyrics {
		out = append(append(out, "ly"+strconv.Itoa(l.Verse)), spellText(l.Text)...)
		if l.Extend {
			out = append(out, tokExtend)
		}
		if l.Hyphen {
			out = append(out, tokHyphen)
		} else {
			out = append(out, tokText)
		}
	}
	return out
}
