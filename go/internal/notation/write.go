package notation

import (
	"bufio"
	"encoding/xml"
	"fmt"
	"io"
	"math/big"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"
)

type writer struct {
	*bufio.Writer
	div   *big.Rat
	slurs []openSlur // открытые лиги партии
}

type openSlur struct{ number, voice int }

func esc(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(norm.NFC.String(s))) // strings.Builder не возвращает ошибок
	return b.String()
}

// Write пишет партитуру в MusicXML.
func (s *Score) Write(w io.Writer) error {
	out := &writer{Writer: bufio.NewWriter(w), div: s.divisions()}
	out.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<score-partwise version=\"4.0\">\n<part-list>\n")
	var starts []int // первый стан каждой партии
	for i, st := range s.Staves {
		if !st.Braced || i == 0 {
			starts = append(starts, i)
			fmt.Fprintf(out, "<score-part id=\"P%d\"><part-name>%s</part-name></score-part>\n", len(starts), esc(st.Name))
		}
	}
	out.WriteString("</part-list>\n")
	for p, from := range starts {
		to := len(s.Staves)
		if p+1 < len(starts) {
			to = starts[p+1]
		}
		fmt.Fprintf(out, "<part id=\"P%d\">\n", p+1)
		out.slurs = nil
		time := ""
		for i := range s.Bars {
			time = out.bar(&s.Bars[i], i, from, to, time)
		}
		out.WriteString("</part>\n")
	}
	out.WriteString("</score-partwise>\n")
	return out.Flush()
}

// divisions — наименьшее деление четверти, в котором целы все длительности.
func (s *Score) divisions() *big.Rat {
	lcm := big.NewInt(1)
	add := func(l *big.Rat) {
		d := new(big.Rat).Mul(l, big.NewRat(4, 1)).Denom()
		lcm.Mul(lcm, new(big.Int).Quo(d, new(big.Int).GCD(nil, nil, lcm, d)))
	}
	for _, b := range s.Bars {
		for _, st := range b.Staves {
			if st.Time != "" {
				add(TimeLength(st.Time))
			}
			for _, v := range st.Voices {
				for i := range v {
					add(v[i].Length())
				}
			}
		}
	}
	return new(big.Rat).SetInt(lcm)
}

func (w *writer) ticks(l *big.Rat) string {
	return new(big.Rat).Mul(l, new(big.Rat).Mul(w.div, big.NewRat(4, 1))).Num().String()
}

func (w *writer) bar(b *Bar, i, from, to int, time string) string {
	number := b.Number
	if number == "" {
		number = strconv.Itoa(i + 1)
	}
	implicit := ""
	if b.Implicit {
		implicit = ` implicit="yes"`
	}
	fmt.Fprintf(w, "<measure number=\"%s\"%s>\n", esc(number), implicit)
	if b.RepeatStart || b.Ending != "" {
		w.WriteString("<barline location=\"left\">")
		if b.RepeatStart {
			w.WriteString("<bar-style>heavy-light</bar-style>")
		}
		if b.Ending != "" {
			fmt.Fprintf(w, "<ending number=\"%s\" type=\"start\">%s</ending>", endingNumber(b.Ending), esc(b.Ending))
		}
		if b.RepeatStart {
			w.WriteString("<repeat direction=\"forward\"/>")
		}
		w.WriteString("</barline>\n")
	}
	time = w.attributes(b, i, from, to, time)
	length := b.Length(time)
	first := true
	for s := from; s < to; s++ {
		for v, voice := range b.Staves[s].Voices {
			if !first {
				fmt.Fprintf(w, "<backup><duration>%s</duration></backup>\n", w.ticks(length))
			}
			first = false
			w.voice(voice, s, from, to, (s-from)*4+v+1, length)
		}
	}
	if first {
		fmt.Fprintf(w, "<forward><duration>%s</duration></forward>\n", w.ticks(length))
	}
	w.barline(b)
	w.WriteString("</measure>\n")
	return time
}

// endingNumber — номера вольты вида "1,2"; без цифр в тексте — "1".
func endingNumber(text string) string {
	n := strings.FieldsFunc(text, func(r rune) bool { return r < '0' || r > '9' })
	if len(n) == 0 {
		return "1"
	}
	return strings.Join(n, ",")
}

func (w *writer) attributes(b *Bar, i, from, to int, time string) string {
	var body strings.Builder
	if i == 0 {
		fmt.Fprintf(&body, "<divisions>%s</divisions>", w.div.Num())
	}
	number := func(s int) string {
		if to-from == 1 {
			return ""
		}
		return fmt.Sprintf(" number=\"%d\"", s-from+1)
	}
	for s := from; s < to; s++ {
		if k := b.Staves[s].Key; k != "" {
			fmt.Fprintf(&body, "<key%s><fifths>%s</fifths></key>", number(s), k[1:])
		}
	}
	for s := from; s < to; s++ {
		t := b.Staves[s].Time
		if t == "" {
			continue
		}
		time = t
		switch t {
		case "senza":
			fmt.Fprintf(&body, "<time%s><senza-misura/></time>", number(s))
			continue
		case "common":
			fmt.Fprintf(&body, "<time%s symbol=\"common\"><beats>4</beats><beat-type>4</beat-type></time>", number(s))
			continue
		case "cut":
			fmt.Fprintf(&body, "<time%s symbol=\"cut\"><beats>2</beats><beat-type>2</beat-type></time>", number(s))
			continue
		}
		n, d, _ := strings.Cut(t, "/")
		fmt.Fprintf(&body, "<time%s><beats>%s</beats><beat-type>%s</beat-type></time>", number(s), n, d)
	}
	if i == 0 && to-from > 1 {
		fmt.Fprintf(&body, "<staves>%d</staves>", to-from)
	}
	for s := from; s < to; s++ {
		if c := b.Staves[s].Clef; c != "" {
			body.WriteString(clefXML(c, number(s)))
		}
	}
	if body.Len() > 0 {
		fmt.Fprintf(w, "<attributes>%s</attributes>\n", body.String())
	}
	return time
}

func clefXML(token, number string) string {
	name, octave := token[1:], ""
	if name == "percussion" || name == "TAB" {
		return fmt.Sprintf("<clef%s><sign>%s</sign></clef>", number, name)
	}
	if len(name) > 2 {
		octave = "<clef-octave-change>" + strings.TrimPrefix(name[2:], "+") + "</clef-octave-change>"
	}
	return fmt.Sprintf("<clef%s><sign>%s</sign><line>%s</line>%s</clef>", number, name[:1], name[1:2], octave)
}

func (w *writer) voice(v Voice, staff, from, to, number int, length *big.Rat) {
	now := new(big.Rat)
	for i := range v {
		e := &v[i]
		for _, m := range e.Before {
			w.mark(m, staff, from, to)
		}
		l := e.Length()
		if e.Kind == KindBarRest {
			l = new(big.Rat).Sub(length, now)
		}
		switch {
		case e.Kind == KindEnd:
			continue
		case e.Kind == KindSpace:
			fmt.Fprintf(w, "<forward><duration>%s</duration></forward>\n", w.ticks(l))
		case e.Kind == KindNote:
			for h := range e.Heads {
				w.note(e, &e.Heads[h], h > 0, l, staff, from, to, number)
			}
		case l.Sign() > 0 || e.Grace != "":
			w.note(e, nil, false, l, staff, from, to, number)
		}
		now.Add(now, l)
	}
	if rest := new(big.Rat).Sub(length, now); rest.Sign() > 0 {
		fmt.Fprintf(w, "<forward><duration>%s</duration></forward>\n", w.ticks(rest))
	}
}

func (w *writer) note(e *Event, h *Head, chord bool, l *big.Rat, staff, from, to, voice int) {
	w.WriteString("<note>")
	if e.Grace != "" {
		if e.Grace == "g/" {
			w.WriteString(`<grace slash="yes"/>`)
		} else {
			w.WriteString("<grace/>")
		}
	}
	if chord {
		w.WriteString("<chord/>")
	}
	switch {
	case e.Kind == KindBarRest:
		w.WriteString(`<rest measure="yes"/>`)
	case h == nil:
		w.WriteString("<rest/>")
	default:
		fmt.Fprintf(w, "<pitch><step>%c</step>", h.Step)
		if h.Alter != 0 {
			fmt.Fprintf(w, "<alter>%d</alter>", h.Alter)
		}
		fmt.Fprintf(w, "<octave>%d</octave></pitch>", h.Octave)
	}
	if e.Grace == "" {
		fmt.Fprintf(w, "<duration>%s</duration>", w.ticks(l))
	}
	if h != nil && h.Tie {
		w.WriteString(`<tie type="start"/>`)
	}
	fmt.Fprintf(w, "<voice>%d</voice>", voice)
	if e.Type != "" {
		fmt.Fprintf(w, "<type>%s</type>", e.Type[1:])
	}
	w.WriteString(strings.Repeat("<dot/>", e.Dots))
	if h != nil && h.Accidental != "" {
		fmt.Fprintf(w, "<accidental>%s</accidental>", h.Accidental[1:])
	}
	if a, b, ok := strings.Cut(strings.TrimPrefix(e.Tuplet, "t"), ":"); ok {
		fmt.Fprintf(w, "<time-modification><actual-notes>%s</actual-notes><normal-notes>%s</normal-notes></time-modification>", a, b)
	}
	if h != nil && h.Shape != "" {
		fmt.Fprintf(w, "<notehead>%s</notehead>", h.Shape[1:])
	}
	if to-from > 1 {
		s := staff - from + 1
		if h != nil {
			s = min(max(s+h.Shift, 1), to-from)
		}
		fmt.Fprintf(w, "<staff>%d</staff>", s)
	}
	w.notations(e, h, chord, voice)
	if !chord {
		for _, y := range e.Lyrics {
			w.lyric(y)
		}
	}
	w.WriteString("</note>\n")
}

func (w *writer) notations(e *Event, h *Head, chord bool, voice int) {
	var own, articulations, ornaments strings.Builder
	if h != nil && h.Tie {
		own.WriteString(`<tied type="start"/>`)
	}
	for _, m := range e.Marks {
		if m == "arpeggiate" {
			own.WriteString("<arpeggiate/>") // ставится у каждой ноты аккорда
			continue
		}
		if chord {
			continue
		}
		switch {
		case m == "(":
			n := w.freeSlur()
			w.slurs = append(w.slurs, openSlur{n, voice})
			fmt.Fprintf(&own, `<slur type="start" number="%d"/>`, n)
		case m == ")":
			fmt.Fprintf(&own, `<slur type="stop" number="%d"/>`, w.closeSlur(voice))
		case m == "fermata":
			own.WriteString("<fermata/>")
		case m == "non-arpeggiate":
			own.WriteString(`<non-arpeggiate type="bottom"/>`)
		case strings.HasPrefix(m, "tr") && len(m) <= 4:
			typ := "single"
			if len(m) == 4 {
				typ = map[byte]string{'a': "start", 'z': "stop"}[m[2]]
			}
			fmt.Fprintf(&ornaments, `<tremolo type="%s">%s</tremolo>`, typ, m[len(m)-1:])
		case index[m] >= index["trill-mark"]:
			fmt.Fprintf(&ornaments, "<%s/>", m)
		default:
			fmt.Fprintf(&articulations, "<%s/>", m)
		}
	}
	if ornaments.Len() > 0 {
		own.WriteString("<ornaments>" + ornaments.String() + "</ornaments>")
	}
	if articulations.Len() > 0 {
		own.WriteString("<articulations>" + articulations.String() + "</articulations>")
	}
	if own.Len() > 0 {
		w.WriteString("<notations>" + own.String() + "</notations>")
	}
}

func (w *writer) freeSlur() int {
	for n := 1; ; n++ {
		used := false
		for _, s := range w.slurs {
			used = used || s.number == n
		}
		if !used {
			return n
		}
	}
}

// closeSlur закрывает последнюю лигу своего голоса, а если такой нет — самую раннюю открытую.
func (w *writer) closeSlur(voice int) int {
	if len(w.slurs) == 0 {
		return 1
	}
	at := 0
	for i, s := range w.slurs {
		if s.voice == voice {
			at = i
		}
	}
	n := w.slurs[at].number
	w.slurs = append(w.slurs[:at], w.slurs[at+1:]...)
	return n
}

func (w *writer) lyric(y Lyric) {
	fmt.Fprintf(w, "<lyric number=\"%d\">", y.Verse)
	if y.Text != "" {
		syllabic := "single"
		if y.Hyphen {
			syllabic = "begin"
		}
		fmt.Fprintf(w, "<syllabic>%s</syllabic><text>%s</text>", syllabic, esc(y.Text))
	}
	if y.Extend {
		w.WriteString("<extend/>")
	}
	w.WriteString("</lyric>")
}

func (w *writer) mark(m Mark, staff, from, to int) {
	number := staff - from + 1
	if class[index[m.Token]] == clClef {
		n := ""
		if to-from > 1 {
			n = fmt.Sprintf(" number=\"%d\"", number)
		}
		fmt.Fprintf(w, "<attributes>%s</attributes>\n", clefXML(m.Token, n))
		return
	}
	body, place := "", "above"
	switch t := m.Token; {
	case t == "ch":
		w.harmony(m.Text)
		return
	case t == "w":
		body = "<words>" + esc(m.Text) + "</words>"
	case t == "reh":
		body = "<rehearsal>" + esc(m.Text) + "</rehearsal>"
	case t == tokMetro:
		unit, tempo, _ := strings.Cut(strings.TrimPrefix(m.Text, "d"), "=")
		name := strings.TrimRight(unit, ".")
		body = fmt.Sprintf("<metronome><beat-unit>%s</beat-unit>%s<per-minute>%s</per-minute></metronome>",
			name, strings.Repeat("<beat-unit-dot/>", len(unit)-len(name)), esc(tempo))
	case strings.HasPrefix(t, "dyn"):
		body, place = "<dynamics><"+t[3:]+"/></dynamics>", "below"
	case strings.HasPrefix(t, "wedge"):
		body, place = `<wedge type="`+map[byte]string{'<': "crescendo", '>': "diminuendo", '/': "stop"}[t[5]]+`"/>`, "below"
	case t == "ped":
		body, place = `<pedal type="start"/>`, "below"
	case t == "ped/":
		body, place = `<pedal type="stop"/>`, "below"
	case strings.HasPrefix(t, "ott"):
		body = map[string]string{"ott8+": `type="down" size="8"`, "ott8-": `type="up" size="8"`,
			"ott15+": `type="down" size="15"`, "ott15-": `type="up" size="15"`, "ott/": `type="stop"`}[t]
		body = "<octave-shift " + body + "/>"
	default:
		body = "<" + t + "/>" // segno, coda
	}
	fmt.Fprintf(w, "<direction placement=\"%s\"><direction-type>%s</direction-type><staff>%d</staff></direction>\n", place, body, number)
}

func (w *writer) harmony(text string) {
	chord, bass, _ := strings.Cut(text, "/")
	name := func(tag, s string) (string, string) {
		if s == "" || s[0] < 'A' || s[0] > 'G' {
			return "", s
		}
		rest, alter := s[1:], 0
		for rest != "" && (rest[0] == '#' || rest[0] == 'b') {
			if rest[0] == '#' {
				alter++
			} else {
				alter--
			}
			rest = rest[1:]
		}
		x := fmt.Sprintf("<%s><%s-step>%c</%s-step>", tag, tag, s[0], tag)
		if alter != 0 {
			x += fmt.Sprintf("<%s-alter>%d</%s-alter>", tag, alter, tag)
		}
		return x + "</" + tag + ">", rest
	}
	root, suffix := name("root", chord)
	if root == "" {
		w.mark(Mark{"w", text}, 0, 0, 1)
		return
	}
	kind := "other"
	for _, k := range chordKinds {
		if k[1] == suffix {
			kind = k[0]
		}
	}
	low, _ := name("bass", bass)
	fmt.Fprintf(w, "<harmony>%s<kind text=\"%s\">%s</kind>%s</harmony>\n", root, esc(suffix), kind, low)
}

func (w *writer) barline(b *Bar) {
	if b.Line == "|regular" && !b.EndingStop && !b.Fermata {
		return
	}
	style := strings.TrimPrefix(b.Line, "|")
	if style == "repeat" {
		style = "light-heavy"
	}
	fmt.Fprintf(w, "<barline location=\"right\"><bar-style>%s</bar-style>", style)
	if b.Fermata {
		w.WriteString("<fermata/>")
	}
	if b.EndingStop {
		w.WriteString(`<ending number="1" type="stop"/>`)
	}
	if b.Line == "|repeat" {
		w.WriteString(`<repeat direction="backward"/>`)
	}
	w.WriteString("</barline>\n")
}
