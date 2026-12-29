package evaluate

import (
	"encoding/xml"
	"fmt"
	"math/big"
	"os"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Музыкальное сравнение: в отличие от EvaluateFile не требует одинаковых id партий, номеров
// голосов и числа тактов. Станы сопоставляются сверху вниз, такты выравниваются по содержанию,
// поэтому одна потерянная черта не обнуляет всё, что стоит после неё.

// Count — совпавшие элементы против числа в эталоне и в результате.
type Count struct {
	Match int `json:"match"`
	Ref   int `json:"ref"`
	Got   int `json:"got"`
}

func (c *Count) add(o Count) { c.Match += o.Match; c.Ref += o.Ref; c.Got += o.Got }

// F1 — гармоническое среднее точности и полноты; 1, если элементов нет ни там, ни там.
func (c Count) F1() float64 {
	if c.Ref+c.Got == 0 {
		return 1
	}
	return 2 * float64(c.Match) / float64(c.Ref+c.Got)
}

// StaffReport — счёт одного стана эталона.
type StaffReport struct {
	Name     string `json:"name"`
	Matched  bool   `json:"matched"` // нашёлся ли соответствующий стан в результате
	Notes    Count  `json:"notes"`
	Measures Count  `json:"measures"`
}

// MusicReport — итог музыкального сравнения двух партитур.
type MusicReport struct {
	PitchOnset Count `json:"pitch_onset"` // высота + начало
	Notes      Count `json:"notes"`       // высота + начало + длительность
	Graces     Count `json:"graces"`
	Ties       Count `json:"ties"`
	Slurs      Count `json:"slurs"`
	Syllables  Count `json:"syllables"` // слог + строка + место в такте
	Clefs      Count `json:"clefs"`     // по одному на стан и такт
	Keys       Count `json:"keys"`
	Times      Count `json:"times"`
	// Measures — такты партитуры, где верны ноты всех станов. MeasuresInPlace — те же такты
	// без выравнивания, по порядковому номеру.
	Measures        Count `json:"measures"`
	MeasuresInPlace Count `json:"measures_in_place"`
	// TextErrors / TextLength — расстояние Левенштейна по буквам текста и длина эталона.
	TextErrors int           `json:"text_errors"`
	TextLength int           `json:"text_length"`
	Staves     []StaffReport `json:"staves"`
}

// CER — доля ошибочных букв текста.
func (r *MusicReport) CER() float64 {
	if r.TextLength == 0 {
		if r.TextErrors == 0 {
			return 0
		}
		return 1
	}
	return float64(r.TextErrors) / float64(r.TextLength)
}

type mPitch struct {
	step, alter string
	octave      int
}

type mNote struct {
	mPitch
	onset, duration string
}

type mOnset struct {
	mPitch
	onset string
}

type mMark struct{ onset, kind string }

type mSyllable struct{ onset, verse, text string }

type staffBar struct {
	notes            []mNote
	graces, ties     []mOnset
	slurs            []mMark
	syllables        []mSyllable
	clef, key, meter string
}

type musicStaff struct {
	name string
	bars []staffBar
}

type mxNote struct {
	XMLName   xml.Name
	Divisions string `xml:"divisions"`
	Keys      []struct {
		Number string `xml:"number,attr"`
		Fifths string `xml:"fifths"`
	} `xml:"key"`
	Times []struct {
		Number string   `xml:"number,attr"`
		Beats  []string `xml:"beats"`
		Types  []string `xml:"beat-type"`
		Senza  *string  `xml:"senza-misura"`
	} `xml:"time"`
	Staves string `xml:"staves"`
	Clefs  []struct {
		Number string `xml:"number,attr"`
		Sign   string `xml:"sign"`
		Line   string `xml:"line"`
		Octave string `xml:"clef-octave-change"`
	} `xml:"clef"`
	Duration string    `xml:"duration"`
	Staff    string    `xml:"staff"`
	Rest     *struct{} `xml:"rest"`
	Chord    *struct{} `xml:"chord"`
	Grace    *struct{} `xml:"grace"`
	Cue      *struct{} `xml:"cue"`
	Pitch    *struct {
		Step   string `xml:"step"`
		Alter  string `xml:"alter"`
		Octave int    `xml:"octave"`
	} `xml:"pitch"`
	Unpitched *struct {
		Step   string `xml:"display-step"`
		Octave int    `xml:"display-octave"`
	} `xml:"unpitched"`
	Ties []struct {
		Type string `xml:"type,attr"`
	} `xml:"tie"`
	Slurs []struct {
		Type string `xml:"type,attr"`
	} `xml:"notations>slur"`
	Lyrics []struct {
		Number string   `xml:"number,attr"`
		Text   []string `xml:"text"`
	} `xml:"lyric"`
}

type mxScore struct {
	XMLName xml.Name `xml:"score-partwise"`
	List    []struct {
		ID   string `xml:"id,attr"`
		Name string `xml:"part-name"`
	} `xml:"part-list>score-part"`
	Parts []struct {
		ID       string `xml:"id,attr"`
		Measures []struct {
			Elements []mxNote `xml:",any"`
		} `xml:"measure"`
	} `xml:"part"`
}

// EvaluateMusic сравнивает два файла MusicXML по содержанию.
func EvaluateMusic(actual, expected string) (*MusicReport, error) {
	got, err := loadStaves(actual)
	if err != nil {
		return nil, fmt.Errorf("parse actual %q: %w", actual, err)
	}
	ref, err := loadStaves(expected)
	if err != nil {
		return nil, fmt.Errorf("parse reference %q: %w", expected, err)
	}
	return compareMusic(got, ref), nil
}

func loadStaves(path string) ([]musicStaff, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc mxScore
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, p := range doc.List {
		names[p.ID] = strings.TrimSpace(p.Name)
	}
	var out []musicStaff
	for _, part := range doc.Parts {
		count := 1
		for _, m := range part.Measures {
			for _, el := range m.Elements {
				count = max(count, atoi(el.Staves, 1), atoi(el.Staff, 1))
			}
		}
		staves := make([]musicStaff, count)
		for i := range staves {
			staves[i].name = names[part.ID]
			if count > 1 {
				staves[i].name = fmt.Sprintf("%s/%d", names[part.ID], i+1)
			}
			staves[i].bars = make([]staffBar, len(part.Measures))
		}
		divisions := big.NewRat(1, 1)
		clef, key, meter := make([]string, count), make([]string, count), make([]string, count)
		for mi, m := range part.Measures {
			var cursor, anchor big.Rat
			inner := make([]string, count) // смены ключа внутри такта
			for ei := range m.Elements {
				el := &m.Elements[ei]
				switch el.XMLName.Local {
				case "attributes":
					if el.Divisions != "" {
						if divisions, err = readPositive("divisions", el.Divisions); err != nil {
							return nil, fmt.Errorf("part %q measure %d: %w", part.ID, mi+1, err)
						}
					}
					for _, k := range el.Keys {
						setStaff(key, k.Number, strings.TrimSpace(k.Fifths))
					}
					for _, t := range el.Times {
						s := strings.Join(t.Beats, "+") + "/" + strings.Join(t.Types, "+")
						if t.Senza != nil {
							s = "senza"
						}
						setStaff(meter, t.Number, s)
					}
					for _, c := range el.Clefs {
						v := strings.TrimSpace(c.Sign)
						if v != "TAB" && v != "percussion" { // у них линия ничего не значит
							v += strings.TrimSpace(c.Line)
						}
						if o := strings.TrimSpace(c.Octave); o != "" && o != "0" {
							v += "^" + o
						}
						if cursor.Sign() == 0 {
							setStaff(clef, c.Number, v)
							continue
						}
						if n := atoi(c.Number, 1); n <= count {
							inner[n-1] += " " + v + "@" + cursor.RatString()
						}
					}
				case "backup", "forward":
					d, err := readPositive("duration", el.Duration)
					if err != nil {
						return nil, fmt.Errorf("part %q measure %d: %w", part.ID, mi+1, err)
					}
					d.Quo(d, divisions)
					if el.XMLName.Local == "backup" {
						cursor.Sub(&cursor, d)
					} else {
						cursor.Add(&cursor, d)
					}
				case "note":
					bar := &staves[atoi(el.Staff, 1)-1].bars[mi]
					if err := addNote(bar, el, divisions, &cursor, &anchor); err != nil {
						return nil, fmt.Errorf("part %q measure %d: %w", part.ID, mi+1, err)
					}
				}
			}
			for i := range staves {
				b := &staves[i].bars[mi]
				b.clef, b.key, b.meter = clef[i]+inner[i], key[i], meter[i]
				if inner[i] != "" {
					last := strings.Fields(inner[i])
					clef[i], _, _ = strings.Cut(last[len(last)-1], "@")
				}
			}
		}
		out = append(out, staves...)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("score has no parts")
	}
	return out, nil
}

// setStaff ставит значение на указанный стан; без номера оно действует на всю партию.
func setStaff(dst []string, number, value string) {
	if n := atoi(number, 0); n > 0 && n <= len(dst) {
		dst[n-1] = value
		return
	}
	for i := range dst {
		dst[i] = value
	}
}

func atoi(s string, fallback int) int {
	var n int
	if _, err := fmt.Sscan(strings.TrimSpace(s), &n); err != nil || n < 0 {
		return fallback
	}
	return n
}

func addNote(bar *staffBar, el *mxNote, divisions, cursor, anchor *big.Rat) error {
	if el.Chord == nil {
		anchor.Set(cursor)
	}
	onset := anchor.RatString()
	duration := new(big.Rat)
	if el.Grace == nil {
		d, err := readPositive("duration", el.Duration)
		if err != nil {
			return err
		}
		duration.Quo(d, divisions)
		if el.Chord == nil {
			cursor.Add(cursor, duration)
		}
	}
	for _, l := range el.Lyrics {
		if text := normalText(strings.Join(l.Text, "")); text != "" {
			bar.syllables = append(bar.syllables, mSyllable{onset, verseNumber(l.Number), text})
		}
	}
	for _, s := range el.Slurs {
		if s.Type == "start" || s.Type == "stop" {
			bar.slurs = append(bar.slurs, mMark{onset, s.Type})
		}
	}
	if el.Rest != nil || el.Cue != nil {
		return nil
	}
	var p mPitch
	switch {
	case el.Pitch != nil:
		p = mPitch{step: strings.TrimSpace(el.Pitch.Step), alter: "0", octave: el.Pitch.Octave}
		if a := strings.TrimSpace(el.Pitch.Alter); a != "" {
			v, err := readDecimal(a)
			if err != nil {
				return fmt.Errorf("pitch alter: %w", err)
			}
			p.alter = v.RatString()
		}
	case el.Unpitched != nil:
		p = mPitch{step: strings.TrimSpace(el.Unpitched.Step), alter: "unpitched", octave: el.Unpitched.Octave}
	default:
		return fmt.Errorf("note has neither pitch nor rest")
	}
	if el.Grace != nil {
		bar.graces = append(bar.graces, mOnset{p, onset})
		return nil
	}
	bar.notes = append(bar.notes, mNote{p, onset, duration.RatString()})
	for _, t := range el.Ties {
		if t.Type == "start" {
			bar.ties = append(bar.ties, mOnset{p, onset})
		}
	}
	return nil
}

// verseNumber — номер строки текста: Sibelius пишет "part1verse2" там, где остальные пишут "2".
func verseNumber(s string) string {
	s = strings.TrimSpace(s)
	if _, verse, ok := strings.Cut(s, "verse"); ok {
		s = verse
	}
	if s == "" {
		return "1"
	}
	return s
}

// normalText оставляет буквы и диакритику слога: регистр сохраняется, пунктуация и дефисы — нет.
func normalText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsMark(r) {
			return r
		}
		return -1
	}, norm.NFC.String(s))
}

func countOf[T comparable](got, ref []T) Count {
	left := make(map[T]int, len(ref))
	for _, v := range ref {
		left[v]++
	}
	c := Count{Ref: len(ref), Got: len(got)}
	for _, v := range got {
		if left[v] > 0 {
			left[v]--
			c.Match++
		}
	}
	return c
}

func onsets(notes []mNote) []mOnset {
	out := make([]mOnset, len(notes))
	for i, n := range notes {
		out[i] = mOnset{n.mPitch, n.onset}
	}
	return out
}

// pairStaves сопоставляет станы сверху вниз: индекс стана результата для каждого стана эталона
// или -1. При разном числе станов выбирается вариант с наибольшим числом общих высот.
func pairStaves(got, ref []musicStaff) []int {
	out := make([]int, len(ref))
	if len(got) == len(ref) {
		for i := range out {
			out[i] = i
		}
		return out
	}
	pitches := func(s musicStaff) []mPitch {
		var p []mPitch
		for _, b := range s.bars {
			for _, n := range b.notes {
				p = append(p, n.mPitch)
			}
		}
		return p
	}
	gp := make([][]mPitch, len(got))
	for j := range got {
		gp[j] = pitches(got[j])
	}
	pairs := align(len(ref), len(got), func(i, j int) float64 {
		return float64(countOf(gp[j], pitches(ref[i])).Match) + 0.01
	})
	for i := range out {
		out[i] = -1
	}
	for _, p := range pairs {
		if p[0] >= 0 && p[1] >= 0 {
			out[p[0]] = p[1]
		}
	}
	return out
}

// align — монотонное выравнивание двух рядов с наибольшей суммой score; пропуск ничего не стоит.
// Возвращает пары (i, j), где -1 — элемент без пары.
func align(n, m int, score func(i, j int) float64) [][2]int {
	best := make([][]float64, n+1)
	cell := make([][]float64, n+1)
	for i := range best {
		best[i], cell[i] = make([]float64, m+1), make([]float64, m+1)
	}
	for i := 1; i <= n; i++ {
		for j := 1; j <= m; j++ {
			cell[i][j] = score(i-1, j-1)
			best[i][j] = max(best[i-1][j], best[i][j-1], best[i-1][j-1]+cell[i][j])
		}
	}
	var out [][2]int
	for i, j := n, m; i > 0 || j > 0; {
		switch {
		case i > 0 && j > 0 && best[i][j] == best[i-1][j-1]+cell[i][j]:
			i, j = i-1, j-1
			out = append(out, [2]int{i, j})
		case i > 0 && best[i][j] == best[i-1][j]:
			i--
			out = append(out, [2]int{i, -1})
		default:
			j--
			out = append(out, [2]int{-1, j})
		}
	}
	slices.Reverse(out)
	return out
}

func compareMusic(got, ref []musicStaff) *MusicReport {
	r := &MusicReport{Staves: make([]StaffReport, len(ref))}
	pair := pairStaves(got, ref)
	var extra []int // станы результата, которых нет в эталоне
	used := map[int]bool{}
	for i, g := range pair {
		r.Staves[i] = StaffReport{Name: ref[i].name, Matched: g >= 0}
		used[g] = true
	}
	for j := range got {
		if !used[j] {
			extra = append(extra, j)
		}
	}
	nRef, nGot := barCount(ref), barCount(got)
	empty := &staffBar{}
	at := func(staves []musicStaff, s, m int) *staffBar {
		if s < 0 || m < 0 || m >= len(staves[s].bars) {
			return empty
		}
		return &staves[s].bars[m]
	}
	exact := func(m, g int) bool {
		for i := range ref {
			if c := countOf(at(got, pair[i], g).notes, at(ref, i, m).notes); c.Match != c.Ref || c.Match != c.Got {
				return false
			}
		}
		for _, j := range extra {
			if len(at(got, j, g).notes) > 0 {
				return false
			}
		}
		return true
	}
	// Совпавшие начало и конец сопоставляются сразу: на сборниках в тысячи тактов полная
	// таблица выравнивания строилась бы минутами.
	head, tail := 0, 0
	for head < min(nRef, nGot) && exact(head, head) {
		head++
	}
	for tail < min(nRef, nGot)-head && exact(nRef-1-tail, nGot-1-tail) {
		tail++
	}
	middle := align(nRef-head-tail, nGot-head-tail, func(m, g int) float64 {
		m, g = m+head, g+head
		var po, full Count
		for i := range ref {
			a, b := at(got, pair[i], g).notes, at(ref, i, m).notes
			po.add(countOf(onsets(a), onsets(b)))
			full.add(countOf(a, b))
		}
		if po.Ref+po.Got == 0 {
			return 0.3 // два пустых такта похожи, но слабее, чем совпавшие ноты
		}
		return po.F1() + 0.1*full.F1() + 0.01
	})
	var bars [][2]int
	for i := range head {
		bars = append(bars, [2]int{i, i})
	}
	for _, p := range middle {
		for k := range p {
			if p[k] >= 0 {
				p[k] += head
			}
		}
		bars = append(bars, p)
	}
	for i := tail; i > 0; i-- {
		bars = append(bars, [2]int{nRef - i, nGot - i})
	}
	r.Measures = Count{Ref: nRef, Got: nGot}
	r.MeasuresInPlace = r.Measures
	for m := 0; m < min(nRef, nGot); m++ {
		if exact(m, m) {
			r.MeasuresInPlace.Match++
		}
	}
	for _, p := range bars {
		m, g := p[0], p[1]
		if m >= 0 && g >= 0 && exact(m, g) {
			r.Measures.Match++
		}
		for i := range ref {
			a, b := at(got, pair[i], g), at(ref, i, m)
			notes := countOf(a.notes, b.notes)
			r.addBar(a, b, notes)
			st := &r.Staves[i]
			st.Notes.add(notes)
			bar := Count{}
			if m >= 0 {
				bar.Ref = 1
			}
			if g >= 0 && pair[i] >= 0 {
				bar.Got = 1
			}
			if bar.Ref == 1 && bar.Got == 1 {
				if notes.Match == notes.Ref && notes.Match == notes.Got {
					bar.Match = 1
				}
				r.Clefs.add(state(a.clef, b.clef))
				r.Keys.add(state(a.key, b.key))
				r.Times.add(state(a.meter, b.meter))
			}
			st.Measures.add(bar)
		}
		for _, j := range extra {
			a := at(got, j, g)
			r.addBar(a, empty, countOf(a.notes, nil))
		}
	}
	for i := range ref {
		var g []staffBar
		if pair[i] >= 0 {
			g = got[pair[i]].bars
		}
		r.addText(g, ref[i].bars)
	}
	for _, j := range extra {
		r.addText(got[j].bars, nil)
	}
	return r
}

func barCount(staves []musicStaff) int {
	n := 0
	for _, s := range staves {
		n = max(n, len(s.bars))
	}
	return n
}

func state(got, ref string) Count {
	c := Count{Ref: 1, Got: 1}
	if got == ref {
		c.Match = 1
	}
	return c
}

func (r *MusicReport) addBar(got, ref *staffBar, notes Count) {
	r.Notes.add(notes)
	r.PitchOnset.add(countOf(onsets(got.notes), onsets(ref.notes)))
	r.Graces.add(countOf(got.graces, ref.graces))
	r.Ties.add(countOf(got.ties, ref.ties))
	r.Slurs.add(countOf(got.slurs, ref.slurs))
	r.Syllables.add(countOf(got.syllables, ref.syllables))
}

// addText считает ошибки по буквам: каждая строка текста стана читается подряд, без привязки к нотам.
func (r *MusicReport) addText(got, ref []staffBar) {
	a, b := verses(got), verses(ref)
	all := map[string]bool{}
	for v := range a {
		all[v] = true
	}
	for v := range b {
		all[v] = true
	}
	for v := range all {
		r.TextErrors += levenshtein([]rune(a[v]), []rune(b[v]))
		r.TextLength += len([]rune(b[v]))
	}
}

func verses(bars []staffBar) map[string]string {
	out := map[string]string{}
	for _, b := range bars {
		for _, s := range b.syllables {
			out[s.verse] += s.text
		}
	}
	return out
}

func levenshtein(a, b []rune) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i, x := range a {
		diagonal := row[0]
		row[0] = i + 1
		for j, y := range b {
			cost := diagonal
			if x != y {
				cost++
			}
			diagonal = row[j+1]
			row[j+1] = min(cost, row[j]+1, diagonal+1)
		}
	}
	return row[len(b)]
}

// Add прибавляет счёт другого произведения; счёт по станам не складывается.
func (r *MusicReport) Add(o *MusicReport) {
	r.PitchOnset.add(o.PitchOnset)
	r.Notes.add(o.Notes)
	r.Graces.add(o.Graces)
	r.Ties.add(o.Ties)
	r.Slurs.add(o.Slurs)
	r.Syllables.add(o.Syllables)
	r.Clefs.add(o.Clefs)
	r.Keys.add(o.Keys)
	r.Times.add(o.Times)
	r.Measures.add(o.Measures)
	r.MeasuresInPlace.add(o.MeasuresInPlace)
	r.TextErrors += o.TextErrors
	r.TextLength += o.TextLength
}
