package notation

import (
	"archive/zip"
	"bytes"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const attrs = `<attributes><divisions>4</divisions><key><fifths>%K</fifths></key><time><beats>4</beats><beat-type>4</beat-type></time><clef><sign>G</sign><line>2</line></clef></attributes>`

func note(pitch, rest string) string {
	alter := ""
	switch {
	case strings.Contains(pitch, "#"):
		alter = "<alter>1</alter>"
	case strings.Contains(pitch, "b"):
		alter = "<alter>-1</alter>"
	}
	return `<note><pitch><step>` + pitch[:1] + `</step>` + alter + `<octave>` + pitch[len(pitch)-1:] + `</octave></pitch>` + rest + `</note>`
}

const quarter = `<duration>4</duration><type>quarter</type>`

func score(key string, bars ...string) string {
	var b strings.Builder
	b.WriteString(`<score-partwise><part-list><score-part id="P1"><part-name>S</part-name></score-part></part-list><part id="P1">`)
	for i, m := range bars {
		if i == 0 {
			m = strings.Replace(attrs, "%K", key, 1) + m
		}
		b.WriteString(`<measure number="1">` + m + `</measure>`)
	}
	return b.String() + `</part></score-partwise>`
}

func read(t *testing.T, x string) *Score {
	t.Helper()
	s, err := Read(strings.NewReader(x))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func encode(s *Score) []string { return s.Encode(0, len(s.Bars), NewState(len(s.Staves))) }

// round кодирует, разбирает и пишет обратно в MusicXML; повторное чтение обязано дать те же токены.
func round(t *testing.T, x string) (tokens string, back *Score) {
	t.Helper()
	toks := encode(read(t, x))
	back, _, err := Decode(toks, nil)
	if err != nil {
		t.Fatalf("%v\n%s", err, strings.Join(toks, " "))
	}
	var out bytes.Buffer
	if err := back.Write(&out); err != nil {
		t.Fatal(err)
	}
	again := encode(read(t, out.String()))
	if !reflect.DeepEqual(again, toks) {
		t.Fatalf("круг изменил запись:\n%s\n%s", strings.Join(toks, " "), strings.Join(again, " "))
	}
	return strings.Join(toks, " "), back
}

func pitches(s *Score) string {
	var out []string
	for _, b := range s.Bars {
		for _, st := range b.Staves {
			for _, v := range st.Voices {
				for _, e := range v {
					for _, h := range e.Heads {
						out = append(out, string(h.Step)+map[int]string{-2: "bb", -1: "b", 1: "#", 2: "##"}[h.Alter]+string(rune('0'+h.Octave)))
					}
				}
			}
		}
	}
	return strings.Join(out, " ")
}

// Знак действует до конца такта на своей высоте, лига переносит его через черту, тональность — всегда.
func TestAccidentals(t *testing.T) {
	sharp := quarter + `<accidental>sharp</accidental>`
	x := score("1",
		note("F#4", quarter)+note("C#5", sharp)+note("C#5", quarter)+note("C4", quarter),
		note("C5", quarter)+note("G4", quarter)+note("G4", quarter)+note("G#4", `<duration>4</duration><tie type="start"/><type>quarter</type><accidental>sharp</accidental>`),
		note("G#4", quarter)+note("G4", quarter)+note("F#4", quarter)+note("F#4", quarter))
	tokens, back := round(t, x)
	if got, want := pitches(back), "F#4 C#5 C#5 C4 C5 G4 G4 G#4 G#4 G4 F#4 F#4"; got != want {
		t.Errorf("pitches = %s, want %s", got, want)
	}
	if !strings.HasPrefix(tokens, "M S cG2 k1 tn4 td4 V n p-3 dquarter n asharp p1 dquarter") {
		t.Errorf("tokens = %s", tokens)
	}
}

func TestMissingAccidentalIsReported(t *testing.T) {
	s := read(t, score("0", note("F#4", quarter)))
	encode(s)
	if s.Losses["знак альтерации не напечатан"] != 1 {
		t.Errorf("losses = %v", s.Losses)
	}
}

func TestClefsAndOttava(t *testing.T) {
	for clef, middle := range map[string]string{"cG2": "B4", "cF4": "D3", "cC3": "C4", "cC4": "A3", "cG2-1": "B3", "cG2+1": "B5", "cC1": "G4", "cF3": "F3"} {
		s, _, err := Decode(strings.Fields("M S "+clef+" k0 V n p0 dwhole |regular"), nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := pitches(s); got != middle {
			t.Errorf("%s: средняя линия %s, want %s", clef, got, middle)
		}
	}
	shift := func(typ string) string {
		return `<direction><direction-type><octave-shift type="` + typ + `" size="8"/></direction-type></direction>`
	}
	bass := `<attributes><clef><sign>F</sign><line>4</line></clef></attributes>`
	tokens, back := round(t, score("0", shift("down")+note("B5", quarter)+shift("stop")+note("B4", quarter)+bass+note("D3", quarter)+note("D3", quarter)))
	if got := pitches(back); got != "B5 B4 D3 D3" || strings.Count(tokens, " p0 ") != 4 {
		t.Errorf("%s: %s", got, tokens)
	}
}

// Состояние переносится между системами: размер и лига из предыдущего отрезка не теряются.
func TestSegments(t *testing.T) {
	tied := `<duration>16</duration><tie type="start"/><type>whole</type><accidental>flat</accidental>`
	s := read(t, score("0", note("Bb4", tied), note("Bb4", `<duration>16</duration><type>whole</type>`)))
	es, ds := NewState(1), NewState(1)
	var got []string
	for i := range s.Bars {
		toks := s.Encode(i, i+1, es)
		if !strings.HasPrefix(strings.Join(toks, " "), "M S cG2 k0") {
			t.Errorf("система %d без ключа: %v", i, toks)
		}
		part, _, err := Decode(toks, ds)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, pitches(part))
	}
	if strings.Join(got, " ") != "Bb4 Bb4" || ds.Time[0] != "4/4" {
		t.Errorf("got %v, time %v", got, ds.Time)
	}
}

func TestGrandStaffTextAndMarks(t *testing.T) {
	x := `<score-partwise><part-list><score-part id="P1"><part-name>Piano</part-name></score-part></part-list><part id="P1"><measure number="1">
<barline location="left"><ending number="1" type="start">1.</ending><repeat direction="forward"/></barline>
<attributes><divisions>12</divisions><key><fifths>0</fifths></key><time symbol="common"><beats>4</beats><beat-type>4</beat-type></time><staves>2</staves><clef number="1"><sign>G</sign><line>2</line></clef><clef number="2"><sign>F</sign><line>4</line></clef></attributes>
<direction><direction-type><words>Не спеша</words></direction-type><staff>1</staff></direction>
<direction><direction-type><metronome><beat-unit>quarter</beat-unit><beat-unit-dot/><per-minute>60</per-minute></metronome></direction-type></direction>
<direction><direction-type><dynamics><mf/></dynamics></direction-type><staff>2</staff></direction>
<harmony><root><root-step>B</root-step><root-alter>-1</root-alter></root><kind>minor-seventh</kind></harmony>
<note><grace slash="yes"/><pitch><step>D</step><octave>5</octave></pitch><voice>1</voice><type>eighth</type><staff>1</staff></note>
<note><pitch><step>C</step><octave>5</octave></pitch><duration>8</duration><voice>1</voice><type>quarter</type><time-modification><actual-notes>3</actual-notes><normal-notes>2</normal-notes></time-modification><staff>1</staff><notations><slur type="start" number="1"/><articulations><tenuto/><accent/></articulations></notations><lyric number="part1verse1"><syllabic>begin</syllabic><text>тё</text></lyric><lyric number="2"><text>й &amp; я</text><extend/></lyric></note>
<note><pitch><step>E</step><octave>3</octave></pitch><duration>4</duration><voice>1</voice><type>eighth</type><time-modification><actual-notes>3</actual-notes><normal-notes>2</normal-notes></time-modification><staff>2</staff><notations><slur type="stop" number="1"/></notations></note>
<note><rest/><duration>36</duration><voice>1</voice><type>half</type><dot/><staff>1</staff></note>
<backup><duration>48</duration></backup>
<note><rest measure="yes"/><duration>48</duration><voice>5</voice><staff>2</staff></note>
<direction><direction-type><wedge type="stop"/></direction-type><staff>2</staff></direction>
<barline location="right"><bar-style>light-heavy</bar-style><fermata/><ending number="1" type="stop"/><repeat direction="backward"/></barline>
</measure></part></score-partwise>`
	tokens, back := round(t, x)
	for _, want := range []string{"M |: volta '1 '. /t S cG2 k0 common V", "mm dquarter dot '6 '0 /t", "ch 'B 'b 'm '7 /t n g/ p2 deighth",
		"n p1 dquarter t3:2 ( tenuto accent"[:18], "ly1 'т 'е '\u0308 /-", "ext /t", "n x+ p1 deighth t3:2 )", "B cF4 k0 common V dynmf mr wedge/ end volta/ bferm |repeat"} {
		if !strings.Contains(tokens, want) {
			t.Errorf("нет %q в\n%s", want, tokens)
		}
	}
	if issues := back.Validate(); len(issues) != 0 {
		t.Errorf("issues = %v", issues)
	}
	var out bytes.Buffer
	if err := back.Write(&out); err != nil || !strings.Contains(out.String(), "<text>тё</text>") {
		t.Errorf("текст должен писаться собранными буквами: %v", err)
	}
}

func TestReadRejectsAndReports(t *testing.T) {
	for _, x := range []string{"", "<a", "<score-timewise/>", "<score-partwise/>",
		score("0", note("C4", "<duration>x</duration>")), strings.Replace(score("0", note("C4", quarter)), "<divisions>4", "<divisions>0", 1)} {
		if _, err := Read(strings.NewReader(x)); err == nil {
			t.Errorf("принят %q", x)
		}
	}
	s := read(t, score("0", note("C4", `<duration>4</duration><type>quarter</type><notations><technical><fingering>1</fingering></technical></notations>`)+
		note("D4", `<duration>4</duration><type>half</type>`)+note("E4", quarter+`<lyric><text>漢</text></lyric>`)))
	for _, l := range []string{"знак technical", "начертание не равно длительности", "символ '漢' U+6F22"} {
		if s.Losses[l] != 1 {
			t.Errorf("не сообщено %q: %v", l, LossList(s.Losses))
		}
	}
}

func TestHiddenNotesInChord(t *testing.T) {
	hide := func(n string) string { return strings.Replace(n, "<note>", `<note print-object="no">`, 1) }
	chord := func(p string) string { return strings.Replace(note(p, quarter), "<note>", "<note><chord/>", 1) }
	_, back := round(t, score("0", note("C4", quarter)+hide(chord("E4"))+hide(note("C4", quarter))+chord("G4")+hide(note("A4", quarter))+note("B4", quarter)))
	if got := pitches(back); got != "C4 G4 B4" {
		t.Errorf("pitches = %s", got)
	}
}

func TestReadMXL(t *testing.T) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, body := range map[string]string{"META-INF/container.xml": `<container><rootfiles><rootfile full-path="s.xml"/></rootfiles></container>`, "s.xml": score("0", note("C4", quarter))} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "a.mxl")
	if err := os.WriteFile(file, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := ReadFile(file)
	if err != nil || len(s.Bars) != 1 {
		t.Fatalf("%v %v", s, err)
	}
}

func TestDecodeErrors(t *testing.T) {
	for _, toks := range []string{"", "M", "V", "M S k0 cG2", "M S V |regular", "M S V n dquarter", "M S V n p0 tie tie", "M S V dynp |regular",
		"M S V n p0 dquarter |regular M S V n p0 dquarter S", "nope", "M B"} {
		if _, _, err := Decode(strings.Fields(toks), nil); err == nil {
			t.Errorf("принято %q", toks)
		}
	}
	if _, _, err := Decode(strings.Fields("M S V mr |regular"), NewState(2)); err == nil {
		t.Error("чужое состояние принято")
	}
	if err := new(Grammar).Next(len(Vocabulary)); err == nil {
		t.Error("номер вне словаря принят")
	}
}

// Что бы модель ни выбирала из допустимых токенов, результат разбирается, пишется в MusicXML
// и читается обратно; тупиков, где нельзя выбрать ничего, нет.
func TestGrammarAlwaysYieldsReadableScore(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	mask := make([]bool, len(Vocabulary))
	finish := map[string]bool{}
	for _, f := range []string{"|regular", tokText, "p0", "dquarter", "td4", tokTail, tokVoice, tokStaff, tokBrace, tokBarRest, "'a"} {
		finish[f] = true
	}
	for trial := range 300 {
		var g Grammar
		for step := 0; step < 3000; step++ {
			g.Allowed(mask)
			var pool, closing []int
			for id, ok := range mask {
				if ok && id != EOS {
					pool = append(pool, id)
					if finish[Vocabulary[id]] {
						closing = append(closing, id)
					}
				}
			}
			if len(pool) == 0 {
				t.Fatalf("тупик: этап %d", g.stage)
			}
			if step > 200 && g.Done() {
				break
			}
			if step > 200 && len(closing) > 0 {
				pool = closing
			}
			if err := g.Next(pool[rng.Intn(len(pool))]); err != nil {
				t.Fatal(err)
			}
		}
		if !g.Done() {
			t.Fatalf("проба %d не закончилась: этап %d", trial, g.stage)
		}
		s, _, err := g.Score(nil)
		if err != nil {
			t.Fatal(err)
		}
		s.Validate()
		var out bytes.Buffer
		if err := s.Write(&out); err != nil {
			t.Fatal(err)
		}
		if _, err := Read(&out); err != nil {
			t.Fatalf("проба %d: %v", trial, err)
		}
	}
}

func TestValidate(t *testing.T) {
	rules := func(tokens string) string {
		s, _, err := Decode(strings.Fields(tokens), nil)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, i := range s.Validate() {
			out = append(out, i.Rule)
		}
		return strings.Join(out, ",")
	}
	whole := "S V n p0 dwhole "
	four := func(bar string) string { // испорченный такт посреди четырёх верных
		ok := "M " + whole + "|regular "
		return "M S tn4 td4 V n p0 dwhole |regular " + ok + "M " + bar + "|regular " + ok + ok
	}
	for name, c := range map[string][2]string{
		"верно":             {four(whole), ""},
		"короткий такт":     {four("S V n p0 dhalf "), RuleTime},
		"длинный такт":      {four("S V n p0 dwhole n p0 dhalf "), RuleTime},
		"затакт и конец":    {"M S tn4 td4 V n p0 dquarter |regular M " + whole + "|regular M S V n p0 dhalf dot |light-heavy", ""},
		"короткий голос":    {four("S V n p0 dwhole V n p0 dhalf "), ""},
		"стан короче":       {"M S V n p0 dwhole S V n p0 dhalf |regular", RuleVoice},
		"слог под паузой":   {"M S V r dwhole ly1 'a /t |regular", RuleText},
		"диапазон":          {"M S V n p20 dwhole ly1 'a /t |regular", RuleRange},
		"зацикливание":      {strings.Repeat("M S V n p0 dwhole ly1 'a /t |regular ", 4), RuleLoop},
		"распев без тактов": {"M S tn4 td4 V n p0 dwhole |regular " + strings.Repeat("M S V n p0 dbreve |regular ", 4), RuleFree},
	} {
		if got := rules(c[0]); got != c[1] {
			t.Errorf("%s: %q, want %q", name, got, c[1])
		}
	}
}

func TestIDs(t *testing.T) {
	ids, err := IDs([]string{"M", "S"})
	if err != nil || len(ids) != 4 || ids[0] != BOS || ids[3] != EOS || Vocabulary[ids[1]] != "M" {
		t.Errorf("%v %v", ids, err)
	}
	if _, err := IDs([]string{"нет"}); err == nil {
		t.Error("неизвестный токен принят")
	}
	if _, ok := ID("M"); !ok || len(class) != len(Vocabulary) || len(badTable) != 0 {
		t.Errorf("словарь: %v", badTable)
	}
}
