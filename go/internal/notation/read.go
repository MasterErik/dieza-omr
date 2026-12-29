package notation

import (
	"errors"
	"fmt"
	"io"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// Read разбирает MusicXML (score-partwise). Невыразимое в токенах попадает в Score.Losses.
func Read(r io.Reader) (*Score, error) {
	root, err := parseXML(r)
	if err != nil {
		return nil, err
	}
	if root.name != "score-partwise" {
		return nil, fmt.Errorf("unsupported root element %q", root.name)
	}
	s := &Score{Losses: map[string]int{}}
	names := map[string]string{}
	if list := root.kid("part-list"); list != nil {
		for _, p := range list.all("score-part") {
			names[p.get("id")] = p.str("part-name")
		}
	}
	parts := root.all("part")
	bars := 0
	for _, p := range parts {
		bars = max(bars, len(p.all("measure")))
	}
	if bars == 0 {
		return nil, errors.New("score has no measures")
	}
	s.Bars = make([]Bar, bars)
	for i, p := range parts {
		if err := s.readPart(p, names[p.get("id")], i == 0); err != nil {
			return nil, fmt.Errorf("part %q: %w", p.get("id"), err)
		}
	}
	for i := range s.Bars {
		if s.Bars[i].Line == "" {
			s.Bars[i].Line = "|regular"
		}
	}
	return s, nil
}

// raw — событие с местом во времени, пока голос не собран.
type raw struct {
	Event
	onset, end *big.Rat
	staff      int
}

type placed struct {
	onset *big.Rat
	staff int
	mark  Mark
}

func (s *Score) readPart(p *node, name string, first bool) error {
	measures := p.all("measure")
	staves := 1
	for _, m := range measures {
		for _, el := range m.kids {
			if el.name == "attributes" || el.name == "note" {
				staves = max(staves, el.num("staves", 1), el.num("staff", 1))
			}
		}
	}
	base := len(s.Staves)
	for i := range staves {
		s.Staves = append(s.Staves, StaffInfo{Name: name, Braced: i > 0})
	}
	for i := range s.Bars {
		s.Bars[i].Staves = append(s.Bars[i].Staves, make([]StaffBar, staves)...)
	}
	divisions := big.NewRat(1, 1)
	for i, m := range measures {
		if err := s.readBar(m, &s.Bars[i], base, staves, divisions, first); err != nil {
			return fmt.Errorf("measure %q: %w", m.get("number"), err)
		}
	}
	return nil
}

func (s *Score) readBar(m *node, bar *Bar, base, staves int, divisions *big.Rat, first bool) error {
	if first {
		bar.Number, bar.Implicit = m.get("number"), m.get("implicit") == "yes"
	}
	cursor, anchor := new(big.Rat), new(big.Rat)
	voices := map[string][]*raw{}
	var order []string
	var marks []placed
	var last *raw // якорь аккорда
	mark := func(staff int, token, text string) {
		marks = append(marks, placed{new(big.Rat).Set(cursor), staff, Mark{token, text}})
	}
	for _, el := range m.kids {
		staff := min(max(el.num("staff", 1), 1), staves) - 1
		switch el.name {
		case "attributes":
			if d := el.str("divisions"); d != "" {
				v, ok := new(big.Rat).SetString(d)
				if !ok || v.Sign() <= 0 {
					return fmt.Errorf("invalid divisions %q", d)
				}
				divisions.Set(v)
			}
			s.readAttributes(el, bar.Staves[base:], cursor, mark)
		case "direction":
			s.readDirection(el, staff, mark)
		case "harmony":
			mark(staff, "ch", s.harmony(el))
		case "barline":
			if first {
				s.readBarline(el, bar)
			}
		case "backup", "forward":
			d, err := length(el, divisions)
			if err != nil {
				return err
			}
			if el.name == "backup" {
				d.Neg(d)
			}
			if cursor.Add(cursor, d).Sign() < 0 {
				s.lose("возврат раньше начала такта") // округление групп в файле
				cursor.SetInt64(0)
			}
		case "note":
			d := new(big.Rat)
			grace := el.kid("grace") != nil
			if !grace {
				var err error
				if d, err = length(el, divisions); err != nil {
					return err
				}
			}
			chord := el.kid("chord") != nil
			if !chord {
				anchor.Set(cursor)
				cursor.Add(cursor, d)
			}
			if chord {
				if last == nil || hidden(el) {
					s.lose("скрытая или мелкая нота")
					continue
				}
				if last.Kind == KindSpace {
					last.Kind = KindNote // первая нота аккорда скрыта, эта напечатана
				}
				s.addHead(last, el, staff)
				s.readNotations(&last.Event, el)
				s.readLyrics(&last.Event, el)
				continue
			}
			e := s.readEvent(el, d, staff)
			if e.Kind == KindEnd {
				last = nil // скрытый знак без собственной длительности
				continue
			}
			e.onset, e.end = new(big.Rat).Set(anchor), new(big.Rat).Add(anchor, d)
			last = e
			key := el.str("voice")
			for len(voices[key]) > 0 && voices[key][len(voices[key])-1].end.Cmp(e.onset) > 0 {
				key += "'" // один номер голоса на двух станах или наложение: разводим по разным голосам
			}
			if _, ok := voices[key]; !ok {
				order = append(order, key)
			}
			voices[key] = append(voices[key], e)
		}
	}
	starts := make([][][]*big.Rat, staves) // начало каждого события по станам и голосам
	for _, key := range order {
		events := voices[key]
		home := homeStaff(events, staves)
		voice, at := s.buildVoice(events, home)
		if len(voice) == 0 {
			continue
		}
		b := &bar.Staves[base+home]
		b.Voices = append(b.Voices, voice)
		starts[home] = append(starts[home], at)
	}
	for _, p := range marks {
		s.place(&bar.Staves[base+p.staff], &starts[p.staff], p)
	}
	return nil
}

func length(el *node, divisions *big.Rat) (*big.Rat, error) {
	d, ok := new(big.Rat).SetString(el.str("duration"))
	if !ok || d.Sign() < 0 {
		return nil, fmt.Errorf("invalid duration %q", el.str("duration"))
	}
	return d.Quo(d, new(big.Rat).Mul(divisions, big.NewRat(4, 1))), nil
}

func homeStaff(events []*raw, staves int) int {
	count := make([]int, staves)
	for _, e := range events {
		if e.Kind != KindSpace {
			count[e.staff]++
		}
	}
	best := events[0].staff
	for i, n := range count {
		if n > count[best] {
			best = i
		}
	}
	return best
}

// buildVoice заполняет пропуски между событиями и возвращает начало каждого события
// (и последним элементом — конец голоса).
func (s *Score) buildVoice(events []*raw, home int) (Voice, []*big.Rat) {
	var voice Voice
	var at []*big.Rat
	now := new(big.Rat)
	heard := false
	for _, e := range events {
		if gap := new(big.Rat).Sub(e.onset, now); gap.Sign() > 0 {
			for _, g := range s.spaces(gap) {
				voice, at = append(voice, g), append(at, new(big.Rat).Set(now))
				now.Add(now, g.Length())
			}
		}
		for i := range e.Heads {
			if e.Heads[i].Shift -= home; e.Heads[i].Shift < -1 || e.Heads[i].Shift > 1 {
				s.lose("нота дальше соседнего стана")
				e.Heads[i].Shift = 0
			}
		}
		heard = heard || e.Kind != KindSpace
		voice, at = append(voice, e.Event), append(at, new(big.Rat).Set(e.onset))
		now.Set(e.end)
	}
	if !heard {
		return nil, nil
	}
	return voice, append(at, new(big.Rat).Set(now))
}

// spaces раскладывает пропуск на записываемые длительности.
func (s *Score) spaces(gap *big.Rat) []Event {
	var out []Event
	left := new(big.Rat).Set(gap)
	for left.Sign() > 0 {
		tuplet := ""
		if d := left.Denom().Int64(); d&(d-1) != 0 {
			for _, t := range []string{"t3:2", "t5:4", "t7:4", "t9:8", "t11:8", "t13:8"} {
				if n := new(big.Rat).Quo(left, tupletRatio[t]).Denom().Int64(); n&(n-1) == 0 {
					tuplet = t
					break
				}
			}
		}
		found := false
		for _, name := range typeNames {
			if l := duration("d"+name, 0, tuplet); l.Cmp(left) <= 0 {
				out = append(out, Event{Kind: KindSpace, Type: "d" + name, Tuplet: tuplet})
				left.Sub(left, l)
				found = true
				break
			}
		}
		if !found || len(out) > 16 {
			s.lose("пропуск не выражается длительностями")
			break
		}
	}
	return out
}

// place ставит знак перед событием, которое начинается в тот же момент.
func (s *Score) place(b *StaffBar, starts *[][]*big.Rat, p placed) {
	for v := range b.Voices {
		at := (*starts)[v]
		for i := range b.Voices[v] {
			if at[i].Cmp(p.onset) == 0 {
				b.Voices[v][i].Before = append(b.Voices[v][i].Before, p.mark)
				return
			}
		}
		if at[len(at)-1].Cmp(p.onset) == 0 {
			b.Voices[v] = append(b.Voices[v], Event{Kind: KindEnd, Before: []Mark{p.mark}})
			(*starts)[v] = append(at[:len(at)-1:len(at)-1], p.onset, p.onset)
			return
		}
	}
	if len(b.Voices) == 0 {
		b.Voices = []Voice{{{Kind: KindEnd, Before: []Mark{p.mark}}}}
		*starts = append(*starts, []*big.Rat{p.onset, p.onset})
		return
	}
	s.lose("знак сдвинут к ближайшей ноте")
	at := (*starts)[0]
	for i := range b.Voices[0] {
		if at[i].Cmp(p.onset) > 0 {
			b.Voices[0][i].Before = append(b.Voices[0][i].Before, p.mark)
			return
		}
	}
	if n := len(b.Voices[0]) - 1; b.Voices[0][n].Kind == KindEnd {
		b.Voices[0][n].Before = append(b.Voices[0][n].Before, p.mark)
		return
	}
	b.Voices[0] = append(b.Voices[0], Event{Kind: KindEnd, Before: []Mark{p.mark}})
	(*starts)[0] = append(at, at[len(at)-1])
}

func (s *Score) readAttributes(el *node, staves []StaffBar, cursor *big.Rat, mark func(int, string, string)) {
	each := func(n *node, f func(i int)) {
		if v, err := strconv.Atoi(n.get("number")); err == nil && v >= 1 && v <= len(staves) {
			f(v - 1)
			return
		}
		for i := range staves {
			f(i)
		}
	}
	for _, k := range el.kids {
		hidden := k.get("print-object") == "no"
		switch k.name {
		case "clef":
			c := "c" + k.str("sign")
			if k.str("sign") != "percussion" && k.str("sign") != "TAB" {
				c += k.str("line")
			}
			if o := k.num("clef-octave-change", 0); o != 0 {
				c += fmt.Sprintf("%+d", o)
			}
			if class[index[c]] != clClef {
				s.lose("ключ " + c[1:])
				continue
			}
			number := max(k.numAttr("number", 1), 1)
			if number > len(staves) {
				continue
			}
			if cursor.Sign() == 0 {
				staves[number-1].Clef = c
			} else {
				mark(number-1, c, "")
			}
		case "key":
			t := "k" + k.str("fifths")
			switch {
			case class[index[t]] != clKey:
				s.lose("нестандартная тональность")
			case cursor.Sign() != 0:
				s.lose("смена тональности внутри такта")
			default:
				each(k, func(i int) { staves[i].Key = t })
			}
		case "time":
			beats, types := k.all("beats"), k.all("beat-type")
			t := k.str("beats") + "/" + k.str("beat-type")
			switch sym := k.get("symbol"); {
			case k.kid("senza-misura") != nil:
				t = "senza"
			case sym == "common" && t == "4/4", sym == "cut" && t == "2/2":
				t = sym
			}
			switch {
			case hidden:
				s.lose("размер не напечатан")
			case len(beats) > 1 || len(types) > 1 || timeTokens(t) == nil:
				s.lose("размер " + t)
			case cursor.Sign() != 0:
				s.lose("смена размера внутри такта")
			default:
				each(k, func(i int) { staves[i].Time = t })
			}
		}
	}
}

func (n *node) numAttr(name string, fallback int) int {
	if v, err := strconv.Atoi(n.get(name)); err == nil {
		return v
	}
	return fallback
}

func timeTokens(t string) []string {
	if i, ok := index[t]; ok && class[i] == clTimeSym {
		return []string{t}
	}
	n, d, _ := strings.Cut(t, "/")
	out := []string{"tn" + n, "td" + d}
	if class[index[out[0]]] != clTimeNum || class[index[out[1]]] != clTimeDen {
		return nil
	}
	return out
}

func (s *Score) readBarline(el *node, bar *Bar) {
	if r := el.kid("repeat"); r != nil {
		if r.get("direction") == "forward" {
			bar.RepeatStart = true
		} else {
			bar.Line = "|repeat"
		}
	}
	if e := el.kid("ending"); e != nil {
		if e.get("type") == "start" {
			if bar.Ending = s.text(e.text); bar.Ending == "" {
				bar.Ending = s.text(e.get("number"))
			}
		} else {
			bar.EndingStop = true
		}
	}
	switch el.get("location") {
	case "left":
		return
	case "middle":
		s.lose("черта внутри такта")
		return
	}
	bar.Fermata = bar.Fermata || el.kid("fermata") != nil
	if style := el.str("bar-style"); style != "" && bar.Line == "" {
		if bar.Line = "|" + style; class[index[bar.Line]] != clLine {
			s.lose("черта " + style)
			bar.Line = ""
		}
	}
}

func (s *Score) readDirection(el *node, staff int, mark func(int, string, string)) {
	for _, dt := range el.all("direction-type") {
		var words []string
		for _, k := range dt.kids {
			switch k.name {
			case "words":
				words = append(words, k.text)
			case "symbol", "accordion-registration", "harp-pedals", "bracket", "dashes", "damp", "damp-all", "eyeglasses",
				"principal-voice", "percussion", "scordatura", "image", "string-mute", "staff-divide", "other-direction":
				s.lose("обозначение " + k.name)
			case "rehearsal":
				if t := s.text(k.text); t != "" {
					mark(staff, "reh", t)
				}
			case "segno", "coda":
				mark(staff, k.name, "")
			case "dynamics":
				for _, d := range k.kids {
					if t := "dyn" + d.name; class[index[t]] == clDynamic {
						mark(staff, t, "")
					} else if t := s.text(d.text); t != "" {
						mark(staff, "w", t)
					} else {
						s.lose("динамика " + d.name)
					}
				}
			case "wedge":
				if t, ok := map[string]string{"crescendo": "wedge<", "diminuendo": "wedge>", "stop": "wedge/"}[k.get("type")]; ok {
					mark(staff, t, "")
				}
			case "pedal":
				switch k.get("type") {
				case "start", "sostenuto":
					mark(staff, "ped", "")
				case "stop", "discontinue":
					mark(staff, "ped/", "")
				case "change":
					mark(staff, "ped/", "")
					mark(staff, "ped", "")
				}
			case "octave-shift":
				t := "ott/"
				if typ := k.get("type"); typ == "down" || typ == "up" {
					t = "ott8"
					if k.get("size") == "15" {
						t = "ott15"
					}
					// down: напечатано ниже, чем звучит, то есть 8va.
					t += map[string]string{"down": "+", "up": "-"}[typ]
				} else if typ != "stop" {
					continue
				}
				mark(staff, t, "")
			case "metronome":
				unit, dots, tempo := "d"+k.str("beat-unit"), len(k.all("beat-unit-dot")), s.text(k.str("per-minute"))
				if len(k.all("beat-unit")) != 1 || typeLength[unit] == nil {
					s.lose("сложный метроном")
					continue
				}
				mark(staff, tokMetro, unit+strings.Repeat(".", dots)+"="+tempo)
			default:
				s.lose("обозначение " + k.name)
			}
		}
		if t := s.text(strings.Join(words, "")); t != "" {
			mark(staff, "w", t)
		}
	}
}

var chordKinds = [][2]string{{"major", ""}, {"minor", "m"}, {"dominant", "7"}, {"major-seventh", "maj7"}, {"minor-seventh", "m7"},
	{"diminished", "dim"}, {"diminished-seventh", "dim7"}, {"augmented", "+"}, {"half-diminished", "m7b5"}, {"major-sixth", "6"},
	{"minor-sixth", "m6"}, {"dominant-ninth", "9"}, {"minor-ninth", "m9"}, {"major-ninth", "maj9"}, {"suspended-fourth", "sus4"},
	{"suspended-second", "sus2"}, {"power", "5"}, {"none", "N.C."}}

func (s *Score) harmony(el *node) string {
	name := func(n *node, step, alter string) string {
		if n == nil {
			return ""
		}
		return n.str(step) + map[string]string{"1": "#", "-1": "b", "2": "##", "-2": "bb"}[n.str(alter)]
	}
	kind := el.str("kind")
	suffix := ""
	if k := el.kid("kind"); k != nil {
		suffix = k.get("text")
	}
	if suffix == "" {
		for _, k := range chordKinds {
			if k[0] == kind {
				suffix = k[1]
			}
		}
	}
	t := name(el.kid("root"), "root-step", "root-alter") + suffix
	if b := name(el.kid("bass"), "bass-step", "bass-alter"); b != "" {
		t += "/" + b
	}
	if len(el.all("degree")) > 0 && el.kid("kind").get("text") == "" {
		s.lose("ступени аккорда")
	}
	return s.text(t)
}

func (s *Score) readEvent(el *node, d *big.Rat, staff int) *raw {
	e := &raw{staff: staff}
	if g := el.kid("grace"); g != nil {
		if e.Grace = "g"; g.get("slash") == "yes" {
			e.Grace = "g/"
		}
	}
	e.Dots = len(el.all("dot"))
	if t := el.str("type"); t != "" {
		e.Type = "d" + t
	}
	if tm := el.kid("time-modification"); tm != nil {
		a, b := tm.num("actual-notes", 1), tm.num("normal-notes", 1)
		if t := fmt.Sprintf("t%d:%d", a, b); tupletRatio[t] != nil {
			e.Tuplet = t
		} else if a != b {
			s.lose("группа " + t[1:])
		}
	}
	rest := el.kid("rest")
	if rest != nil {
		e.Kind = KindRest
		if rest.get("measure") == "yes" || e.Type == "" {
			e.Kind, e.Type, e.Dots, e.Tuplet = KindBarRest, "", 0, ""
		}
	}
	if e.Kind != KindBarRest && (typeLength[e.Type] == nil || e.Grace == "" && duration(e.Type, e.Dots, e.Tuplet).Cmp(d) != 0) {
		// Время важнее начертания: иначе сдвинется весь такт.
		if typ, dots, tuplet, ok := spell(d, e.Tuplet); ok {
			if e.Type != "" {
				s.lose("начертание не равно длительности")
			}
			e.Type, e.Dots, e.Tuplet = typ, dots, tuplet
		} else {
			s.lose("длительность не выражается")
			if typeLength[e.Type] == nil {
				e.Type = "dquarter"
			}
		}
	}
	if hidden(el) {
		if rest == nil {
			s.lose("скрытая или мелкая нота")
		}
		if e.Kind == KindBarRest || e.Grace != "" {
			// Без знака и без собственной длительности: голос просто пуст.
			e.Kind, e.Type, e.Grace = KindEnd, "", ""
		} else {
			e.Kind = KindSpace
		}
		return e
	}
	if e.Kind == KindNote {
		s.addHead(e, el, staff)
	}
	s.readNotations(&e.Event, el)
	s.readLyrics(&e.Event, el)
	return e
}

func hidden(el *node) bool { return el.get("print-object") == "no" || el.kid("cue") != nil }

// spell подбирает запись длительности, сначала без группы, затем с указанной и обычными группами.
func spell(d *big.Rat, tuplet string) (typ string, dots int, group string, ok bool) {
	for _, group := range []string{"", tuplet, "t3:2", "t6:4", "t5:4", "t7:4"} {
		for _, name := range typeNames {
			for dots := range 4 {
				if duration("d"+name, dots, group).Cmp(d) == 0 {
					return "d" + name, dots, group, true
				}
			}
		}
	}
	return "", 0, "", false
}

func (s *Score) addHead(e *raw, el *node, staff int) {
	if e.Kind != KindNote {
		return
	}
	h := Head{Shift: staff} // станет смещением, когда определится домашний стан голоса
	p, step, octave := el.kid("pitch"), "step", "octave"
	if p == nil {
		p, step, octave = el.kid("unpitched"), "display-step", "display-octave"
	}
	h.Step, h.Octave = 'B', 4
	if p != nil {
		if v := p.str(step); len(v) == 1 && v[0] >= 'A' && v[0] <= 'G' {
			h.Step, h.Octave = v[0], p.num(octave, 4)
		}
		if a := p.str("alter"); a != "" {
			v, err := strconv.ParseFloat(a, 64)
			if h.Alter = int(v); err != nil || float64(h.Alter) != v {
				s.lose("микротон")
			}
		}
	}
	if a := el.str("accidental"); a != "" {
		if a == "sharp-sharp" {
			a = "double-sharp"
		}
		if class[index["a"+a]] == clAcc {
			h.Accidental = "a" + a
		} else {
			s.lose("знак " + a)
		}
	}
	if n := el.str("notehead"); n != "" && n != "normal" {
		if class[index["h"+n]] == clShape {
			h.Shape = "h" + n
		} else {
			s.lose("головка " + n)
		}
	}
	for _, t := range el.all("tie") {
		h.Tie = h.Tie || t.get("type") == "start"
	}
	e.Heads = append(e.Heads, h)
}

func (s *Score) readNotations(e *Event, el *node) {
	mark := func(t string) {
		if class[index[t]] != clEventMark {
			s.lose("знак " + t)
			return
		}
		if (t != "(" && t != ")") && slices.Contains(e.Marks, t) {
			return // один знак на аккорд, хотя записан у каждой головки
		}
		e.Marks = append(e.Marks, t)
	}
	for _, n := range el.all("notations") {
		for _, k := range n.kids {
			switch k.name {
			case "slur":
				if t, ok := map[string]string{"start": "(", "stop": ")"}[k.get("type")]; ok {
					mark(t)
				}
			case "tied", "tuplet":
			case "fermata", "arpeggiate", "non-arpeggiate":
				mark(k.name)
			case "articulations", "ornaments":
				for _, a := range k.kids {
					if a.name != "tremolo" {
						mark(a.name)
						continue
					}
					t := map[string]string{"start": "tra", "stop": "trz"}[a.get("type")]
					if t == "" {
						t = "tr"
					}
					mark(t + strings.TrimSpace(a.text))
				}
			default:
				s.lose("знак " + k.name)
			}
		}
	}
	slices.SortStableFunc(e.Marks, func(a, b string) int { return index[a] - index[b] })
}

func (s *Score) readLyrics(e *Event, el *node) {
	for _, l := range el.all("lyric") {
		var parts []string
		for _, t := range l.all("text") {
			parts = append(parts, strings.TrimSpace(t.text))
		}
		syl := Lyric{Verse: verse(l.get("number")), Text: s.text(strings.Join(parts, "‿")), Extend: l.kid("extend") != nil}
		if v := l.str("syllabic"); v == "begin" || v == "middle" {
			syl.Hyphen = true
		}
		if syl.Verse > maxVerse {
			s.lose("куплет больше 12")
			continue
		}
		if syl.Text == "" && !syl.Extend {
			continue
		}
		if slices.ContainsFunc(e.Lyrics, func(y Lyric) bool { return y.Verse == syl.Verse }) {
			s.lose("два слога одного куплета у ноты")
			continue
		}
		e.Lyrics = append(e.Lyrics, syl)
	}
	slices.SortStableFunc(e.Lyrics, func(a, b Lyric) int { return a.Verse - b.Verse })
}

// verse понимает и "2", и "part1verse2" из Sibelius.
func verse(s string) int {
	if _, v, ok := strings.Cut(s, "verse"); ok {
		s = v
	}
	if n, err := strconv.Atoi(s); err == nil && n > 0 {
		return n
	}
	return 1
}

// sameSigns — знаки нотных шрифтов (SMuFL) и двойники, у которых есть обычная запись.
var sameSigns = strings.NewReplacer("\ue550", "‿", "\ue551", "‿", "\ue552", "‿", "\u035c", "‿", "º", "°", "‒", "–", "―", "—",
	"\ue520", "p", "\ue521", "m", "\ue522", "f", "\ue523", "r", "\ue524", "s", "\ue525", "z")

// text приводит строку к разложенной форме, схлопывает пробелы и отбрасывает знаки вне алфавита.
func (s *Score) text(t string) string {
	t = sameSigns.Replace(t)
	t = strings.Join(strings.Fields(norm.NFD.String(t)), " ")
	var last rune
	run := 0
	return strings.Map(func(r rune) rune {
		if _, ok := index["'"+string(r)]; ok {
			if r != last {
				last, run = r, 0
			}
			if run++; run > maxRun {
				return -1 // черта, набранная дефисами: длину она не несёт
			}
			return r
		}
		s.lose(fmt.Sprintf("символ %q U+%04X", r, r))
		return -1
	}, t)
}
