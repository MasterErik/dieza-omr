package notation

import (
	"fmt"
	"strconv"
	"strings"
)

type stage uint8

const (
	atStart stage = iota // начало или между тактами
	atBar
	atVoltaText
	atStaves // после вольты: ждём стан
	atStaff
	atTimeDen
	atVoice
	atMarkText
	atMetroType
	atMetroText
	atNote
	atRest
	atHead
	atAfterPos
	atTail // после длительности: точки, группа, знаки, слоги
	atLyric
	atBarEnd
)

// Grammar — автомат языка: собирает такты и знает, какой токен допустим следующим.
// Модель, выбирающая только из Allowed, не может выдать неразборчивую запись.
type Grammar struct {
	Bars   []Bar
	Staves []StaffInfo

	stage  stage
	rank   int // порядок внутри этапа: ключ < тональность < размер, знак < форма, номер знака ноты…
	voice  Voice
	ev     Event
	open   bool // событие начато и ещё не добавлено в голос
	ended  bool // голос закрыт токеном end
	head   Head
	lyric  Lyric
	text   strings.Builder
	runLen int // подряд одинаковых символов текста
	last   int
}

// maxRun — больше стольких одинаковых символов подряд в нотах не бывает: это зацикливание.
const maxRun = 12

func (g *Grammar) bar() *Bar { return &g.Bars[len(g.Bars)-1] }

func (g *Grammar) staff() *StaffBar {
	b := g.bar()
	return &b.Staves[len(b.Staves)-1]
}

// Allowed отмечает в mask (длиной со словарь) допустимые следующие токены.
func (g *Grammar) Allowed(mask []bool) {
	for i := range mask {
		mask[i] = g.accepts(i)
	}
}

// Done — запись закончена на границе такта.
func (g *Grammar) Done() bool { return g.stage == atStart }

func (g *Grammar) accepts(id int) bool {
	if id < 0 || id >= len(Vocabulary) {
		return false
	}
	c, t := class[id], Vocabulary[id]
	switch g.stage {
	case atStart:
		return t == tokBar || id == EOS
	case atBar:
		return t == tokRepeat && !g.bar().RepeatStart || t == tokEnding || g.acceptsStaff(t)
	case atVoltaText, atMarkText, atMetroText:
		return t == tokDot && g.stage == atMetroText && g.text.Len() == 0 && g.ev.Dots < 3 ||
			g.acceptsChar(id) || t == tokText && (g.text.Len() > 0 || g.stage == atMetroText)
	case atStaves:
		return g.acceptsStaff(t)
	case atStaff:
		switch c {
		case clClef:
			return g.rank < 1
		case clKey:
			return g.rank < 2
		case clTimeNum, clTimeSym:
			return g.rank < 3
		}
		return t == tokVoice || g.acceptsStaff(t) || g.acceptsEnd(id)
	case atTimeDen:
		return c == clTimeDen
	case atVoice:
		return g.acceptsNext(id)
	case atMetroType:
		return c == clType
	case atNote:
		return c == clGrace && g.ev.Grace == "" || g.acceptsHead(id)
	case atRest:
		return c == clType || c == clGrace && g.ev.Grace == "" && g.ev.Kind == KindRest
	case atHead:
		return g.acceptsHead(id)
	case atAfterPos:
		return t == tokTie && g.rank == 0 || c == clType || g.acceptsHead(id)
	case atTail:
		switch {
		case t == tokDot:
			return g.rank == 0 && g.ev.Type != "" && g.ev.Dots < 4
		case c == clTuplet:
			return g.rank == 0 && g.ev.Type != ""
		case c == clEventMark:
			slur := t == "(" || t == ")"
			return g.ev.Kind != KindSpace && (id > g.rank || id == g.rank && slur && len(g.ev.Marks) < 6)
		case c == clVerse:
			n := len(g.ev.Lyrics)
			return g.ev.Kind != KindSpace && (n == 0 || g.ev.Lyrics[n-1].Verse < verseOf(t))
		}
		return g.acceptsNext(id)
	case atLyric:
		if g.lyric.Extend {
			return t == tokText || t == tokHyphen
		}
		return g.acceptsChar(id) || t == tokExtend || g.text.Len() > 0 && (t == tokText || t == tokHyphen)
	case atBarEnd:
		return g.acceptsEnd(id)
	}
	return false
}

func verseOf(t string) int {
	n, _ := strconv.Atoi(t[2:]) // токен класса clVerse
	return n
}

func (g *Grammar) acceptsChar(id int) bool {
	return class[id] == clChar && (id != g.last || g.runLen < maxRun)
}

// acceptsStaff: число и порядок станов во всех тактах отрезка одинаковы.
func (g *Grammar) acceptsStaff(t string) bool {
	if t != tokStaff && t != tokBrace {
		return false
	}
	n := len(g.bar().Staves)
	if len(g.Bars) == 1 {
		return t == tokStaff || n > 0
	}
	return n < len(g.Staves) && g.Staves[n].Braced == (t == tokBrace)
}

func (g *Grammar) acceptsEnd(id int) bool {
	b, t := g.bar(), Vocabulary[id]
	if len(b.Staves) == 0 || len(g.Bars) > 1 && len(b.Staves) != len(g.Staves) {
		return false
	}
	return t == tokEndingStop && !b.EndingStop && !b.Fermata || t == tokBarFerm && !b.Fermata || class[id] == clLine
}

// acceptsNext — что может идти между событиями голоса.
func (g *Grammar) acceptsNext(id int) bool {
	c, t := class[id], Vocabulary[id]
	pending := !g.open && len(g.ev.Before) > 0
	if !g.ended {
		switch {
		case t == tokNote, t == tokRest, t == tokBarRest, t == tokSpace, t == tokMetro,
			c == clClef, c == clPlainMark, c == clDynamic, c == clTextMark:
			return true
		case t == tokTail:
			return pending
		}
	}
	return !pending && (g.open || len(g.voice) > 0) && (t == tokVoice || g.acceptsStaff(t) || g.acceptsEnd(id))
}

func (g *Grammar) acceptsHead(id int) bool {
	level := 0
	if g.stage == atHead {
		level = g.rank
	}
	switch c, t := class[id], Vocabulary[id]; {
	case t == tokUp || t == tokDown:
		return level < 1
	case c == clAcc:
		return level < 2
	case c == clShape:
		return level < 3
	case c == clPos:
		return true
	}
	return false
}

func (g *Grammar) closeEvent() {
	if g.open {
		g.voice = append(g.voice, g.ev)
		g.ev, g.open = Event{}, false
	}
}

func (g *Grammar) closeVoice() {
	g.closeEvent()
	if len(g.voice) > 0 {
		s := g.staff()
		s.Voices = append(s.Voices, g.voice)
	}
	g.voice, g.ended = nil, false
}

func (g *Grammar) takeText() string {
	t := g.text.String()
	g.text.Reset()
	g.last, g.runLen = 0, 0
	return t
}

// Next принимает токен. Недопустимый токен — ошибка, состояние при этом не меняется.
func (g *Grammar) Next(id int) error {
	if !g.accepts(id) {
		name := strconv.Itoa(id)
		if id >= 0 && id < len(Vocabulary) {
			name = Vocabulary[id]
		}
		return fmt.Errorf("token %q is not allowed in measure %d", name, len(g.Bars))
	}
	c, t := class[id], Vocabulary[id]
	if c == clChar {
		if id == g.last {
			g.runLen++
		} else {
			g.last, g.runLen = id, 1
		}
		g.text.WriteString(t[1:])
		return nil
	}
	switch t {
	case "<eos>":
		return nil
	case tokBar:
		g.Bars = append(g.Bars, Bar{})
		g.stage = atBar
		return nil
	case tokRepeat:
		g.bar().RepeatStart = true
		return nil
	case tokEnding:
		g.stage = atVoltaText
		return nil
	case tokStaff, tokBrace:
		if g.stage != atBar && g.stage != atStaves {
			g.closeVoice()
		}
		if len(g.Bars) == 1 {
			g.Staves = append(g.Staves, StaffInfo{Braced: t == tokBrace})
		}
		b := g.bar()
		b.Staves = append(b.Staves, StaffBar{})
		g.stage, g.rank = atStaff, 0
		return nil
	case tokVoice:
		g.closeVoice()
		g.stage = atVoice
		return nil
	case tokEndingStop, tokBarFerm:
		g.closeVoice()
		g.stage = atBarEnd
		g.bar().EndingStop = g.bar().EndingStop || t == tokEndingStop
		g.bar().Fermata = g.bar().Fermata || t == tokBarFerm
		return nil
	case tokText, tokHyphen:
		g.endText(t)
		return nil
	case tokNote, tokRest, tokBarRest, tokSpace, tokTail:
		g.closeEvent()
		g.open, g.rank = true, 0
		switch t {
		case tokNote:
			g.ev.Kind, g.stage = KindNote, atNote
		case tokRest:
			g.ev.Kind, g.stage = KindRest, atRest
		case tokSpace:
			g.ev.Kind, g.stage = KindSpace, atRest
		case tokBarRest:
			g.ev.Kind, g.stage = KindBarRest, atTail
		case tokTail:
			g.ev.Kind, g.stage, g.ended = KindEnd, atVoice, true
			g.closeEvent()
		}
		return nil
	case tokMetro:
		g.closeEvent()
		g.ev.Before = append(g.ev.Before, Mark{Token: t})
		g.stage = atMetroType
		return nil
	case tokUp, tokDown:
		g.head.Shift = map[string]int{tokUp: -1, tokDown: 1}[t]
		g.stage, g.rank = atHead, 1
		return nil
	case tokTie:
		g.ev.Heads[len(g.ev.Heads)-1].Tie = true
		g.rank = 1
		return nil
	case tokExtend:
		g.lyric.Extend = true
		return nil
	case tokDot:
		g.ev.Dots++
		return nil
	}
	switch c {
	case clLine:
		g.closeVoice()
		g.bar().Line = t
		g.stage = atStart
	case clClef:
		if g.stage == atStaff {
			g.staff().Clef, g.rank = t, 1
			break
		}
		g.addMark(t)
	case clKey:
		g.staff().Key, g.rank = t, 2
	case clTimeSym:
		g.staff().Time, g.rank = t, 3
	case clTimeNum:
		g.staff().Time, g.rank, g.stage = t[2:], 3, atTimeDen
	case clTimeDen:
		g.staff().Time += "/" + t[2:]
		g.stage = atStaff
	case clType:
		if g.stage == atMetroType {
			m := &g.ev.Before[len(g.ev.Before)-1]
			m.Text = t
			g.stage = atMetroText
			break
		}
		g.ev.Type = t
		g.stage, g.rank = atTail, 0
	case clTuplet:
		g.ev.Tuplet, g.rank = t, 1
	case clGrace:
		g.ev.Grace = t
	case clAcc:
		g.head.Accidental, g.stage, g.rank = t, atHead, 2
	case clShape:
		g.head.Shape, g.stage, g.rank = t, atHead, 3
	case clPos:
		g.head.pos, _ = strconv.Atoi(t[1:]) // токен класса clPos
		g.ev.Heads = append(g.ev.Heads, g.head)
		g.head, g.stage, g.rank = Head{}, atAfterPos, 0
	case clEventMark:
		g.ev.Marks, g.rank = append(g.ev.Marks, t), id
	case clPlainMark, clDynamic:
		g.addMark(t)
	case clTextMark:
		g.addMark(t)
		g.stage = atMarkText
	case clVerse:
		// После слога знаки ноты уже невозможны.
		g.lyric, g.stage, g.rank = Lyric{Verse: verseOf(t)}, atLyric, len(Vocabulary)
	}
	return nil
}

func (g *Grammar) addMark(t string) {
	g.closeEvent()
	g.ev.Before = append(g.ev.Before, Mark{Token: t})
	g.stage = atVoice
}

func (g *Grammar) endText(t string) {
	switch g.stage {
	case atVoltaText:
		g.bar().Ending, g.stage = g.takeText(), atStaves
	case atMarkText:
		g.ev.Before[len(g.ev.Before)-1].Text = g.takeText()
		g.stage = atVoice
	case atMetroText:
		m := &g.ev.Before[len(g.ev.Before)-1]
		m.Text += strings.Repeat(".", g.ev.Dots) + "=" + g.takeText()
		g.ev.Dots, g.stage = 0, atVoice
	case atLyric:
		g.lyric.Text, g.lyric.Hyphen = g.takeText(), t == tokHyphen
		g.ev.Lyrics = append(g.ev.Lyrics, g.lyric)
		g.stage = atTail
	}
}

// Decode разбирает токены отрезка и вычисляет высоты. st — состояние перед отрезком;
// после вызова — после него. nil означает начало партитуры.
func Decode(tokens []string, st *State) (*Score, *State, error) {
	var g Grammar
	for i, t := range tokens {
		id, ok := index[t]
		if !ok {
			return nil, nil, fmt.Errorf("unknown token %q at %d", t, i)
		}
		if err := g.Next(id); err != nil {
			return nil, nil, fmt.Errorf("token %d: %w", i, err)
		}
	}
	if !g.Done() {
		return nil, nil, fmt.Errorf("measure %d is not finished", len(g.Bars))
	}
	return g.Score(st)
}

// Score завершает разбор законченных тактов.
func (g *Grammar) Score(st *State) (*Score, *State, error) {
	if len(g.Bars) == 0 {
		return nil, nil, fmt.Errorf("no measures")
	}
	if st == nil {
		st = NewState(len(g.Staves))
	}
	if len(st.Clef) != len(g.Staves) {
		return nil, nil, fmt.Errorf("state has %d staves, segment has %d", len(st.Clef), len(g.Staves))
	}
	s := &Score{Staves: g.Staves, Bars: g.Bars, Losses: map[string]int{}}
	for i := range s.Bars {
		b := &s.Bars[i]
		b.Number = strconv.Itoa(i + 1)
		b.walk(st.Clone(), func(h headRef, clef string, ottava int) {
			n := h.head.pos + clefMiddle(clef) + 7*ottava
			n = max(n, 0)
			h.head.Step, h.head.Octave = steps[n%7], n/7
		})
		b.pitches(st, func(h headRef, _ string, _, alter int) { h.head.Alter = alter })
	}
	return s, st, nil
}

// Clone — независимая копия.
func (st *State) Clone() *State {
	c := &State{Clef: append([]string(nil), st.Clef...), Key: append([]string(nil), st.Key...),
		Time: append([]string(nil), st.Time...), Ottava: append([]int(nil), st.Ottava...)}
	for _, t := range st.ties {
		m := make(map[slot]int, len(t))
		for k, v := range t {
			m[k] = v
		}
		c.ties = append(c.ties, m)
	}
	return c
}
