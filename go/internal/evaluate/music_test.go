package evaluate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func music(t *testing.T, actual, reference string) *MusicReport {
	t.Helper()
	r, err := EvaluateMusic(fixture(t, actual), fixture(t, reference))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func want(t *testing.T, name string, got Count, match, ref, actual int) {
	t.Helper()
	if got != (Count{match, ref, actual}) {
		t.Errorf("%s = %+v, want {%d %d %d}", name, got, match, ref, actual)
	}
}

func with(n, extra string) string { return strings.Replace(n, `</note>`, extra+`</note>`, 1) }

func TestMusicIgnoresVoiceNumbersAndPartIDs(t *testing.T) {
	ref := score(part("P1", bar("1", with(note("C", "1"), `<voice>5</voice>`))))
	got := score(part("Voice", bar("7", with(note("C", "1"), `<voice>1</voice>`))))
	r := music(t, got, ref)
	want(t, "notes", r.Notes, 1, 1, 1)
	want(t, "measures", r.Measures, 1, 1, 1)
}

func TestMusicLostBarDoesNotShiftTheRest(t *testing.T) {
	ref := score(part("P1", bar("1", note("C", "1"))+bar("2", note("D", "1"))+bar("3", note("E", "1"))))
	got := score(part("P1", bar("1", note("D", "1"))+bar("2", note("E", "1"))))
	r := music(t, got, ref)
	want(t, "notes", r.Notes, 2, 3, 2)
	want(t, "measures", r.Measures, 2, 3, 2)
	want(t, "in place", r.MeasuresInPlace, 0, 3, 2)
}

func TestMusicDurationErrorKeepsPitchOnset(t *testing.T) {
	ref := score(part("P1", bar("1", note("C", "1"))))
	r := music(t, score(part("P1", bar("1", note("C", "2")))), ref)
	want(t, "pitch+onset", r.PitchOnset, 1, 1, 1)
	want(t, "notes", r.Notes, 0, 1, 1)
	want(t, "measures", r.Measures, 0, 1, 1)
}

func TestMusicMissingStaffIsPairedByContent(t *testing.T) {
	ref := score(part("P1", bar("1", note("C", "1"))) + part("P2", bar("1", note("D", "1"))) + part("P3", bar("1", note("E", "1"))))
	got := score(part("P1", bar("1", note("C", "1"))) + part("P2", bar("1", note("E", "1"))))
	r := music(t, got, ref)
	want(t, "notes", r.Notes, 2, 3, 2)
	want(t, "measures", r.Measures, 0, 1, 1)
	if r.Staves[1].Matched || !r.Staves[2].Matched {
		t.Errorf("staves = %+v", r.Staves)
	}
	// Лишний стан результата — ошибка, а не бесплатные ноты.
	want(t, "extra staff", music(t, ref, got).Notes, 2, 2, 3)
}

func TestMusicGrandStaffAndAttributes(t *testing.T) {
	attrs := `<attributes><divisions>1</divisions><key><fifths>-1</fifths></key><time><beats>2</beats><beat-type>4</beat-type></time><staves>2</staves>` +
		`<clef number="1"><sign>G</sign><line>2</line></clef><clef number="2"><sign>F</sign><line>4</line></clef></attributes>`
	bars := attrs + with(note("C", "2"), `<staff>1</staff>`) + `<backup><duration>2</duration></backup>` + with(note("E", "2"), `<staff>2</staff>`)
	ref := score(part("P1", bar("1", bars)))
	r := music(t, strings.NewReplacer(`<fifths>-1`, `<fifths>1`, `<sign>F`, `<sign>C`).Replace(ref), ref)
	want(t, "notes", r.Notes, 2, 2, 2)
	want(t, "keys", r.Keys, 0, 2, 2)
	want(t, "times", r.Times, 2, 2, 2)
	want(t, "clefs", r.Clefs, 1, 2, 2)
	// Две отдельные партии вместо одной двустрочной — та же музыка.
	split := score(part("P1", bar("1", note("C", "2"))) + part("P2", bar("1", note("E", "2"))))
	want(t, "split", music(t, split, ref).Notes, 2, 2, 2)
}

func TestMusicClefChangeInsideMeasureCarriesOver(t *testing.T) {
	clef := func(s string) string { return `<attributes><clef><sign>` + s + `</sign></clef></attributes>` }
	ref := score(part("P1", bar("1", clef("G")+note("C", "1")+clef("F")+note("D", "1"))+bar("2", note("E", "1"))))
	r := music(t, strings.Replace(ref, clef("F"), "", 1), ref)
	want(t, "clefs", r.Clefs, 0, 2, 2)
	want(t, "same", music(t, ref, ref).Clefs, 2, 2, 2)
}

func TestMusicMarksAndGraces(t *testing.T) {
	grace := `<note><grace/><pitch><step>B</step><octave>4</octave></pitch></note>`
	tied := with(note("C", "1"), `<tie type="start"/><notations><slur type="start"/></notations>`)
	ref := score(part("P1", bar("1", grace+tied+note("D", "1"))))
	r := music(t, score(part("P1", bar("1", note("C", "1")+note("D", "1")))), ref)
	want(t, "notes", r.Notes, 2, 2, 2)
	want(t, "graces", r.Graces, 0, 1, 0)
	want(t, "ties", r.Ties, 0, 1, 0)
	want(t, "slurs", r.Slurs, 0, 1, 0)
	want(t, "same graces", music(t, ref, ref).Graces, 1, 1, 1)
}

func TestMusicLyrics(t *testing.T) {
	sung := func(step, text string) string {
		return with(note(step, "1"), `<lyric number="1"><text>`+text+`</text></lyric>`)
	}
	ref := score(part("P1", bar("1", sung("C", "тё")+sung("D", "мен,"))))
	r := music(t, score(part("P1", bar("1", sung("C", "те")+sung("D", "мен")))), ref)
	want(t, "syllables", r.Syllables, 1, 2, 2) // запятая не ошибка, «е» вместо «ё» — ошибка
	if r.TextErrors != 1 || r.TextLength != 5 {
		t.Errorf("text %d/%d, want 1/5", r.TextErrors, r.TextLength)
	}
	want(t, "sibelius verse", music(t, strings.ReplaceAll(ref, `number="1"><text>`, `number="part3verse1"><text>`), ref).Syllables, 2, 2, 2)
	// Слог под чужой нотой: буквы верны, привязка — нет.
	moved := music(t, score(part("P1", bar("1", note("C", "1")+with(note("D", "1"), `<lyric><text>темен</text></lyric>`)))), score(part("P1", bar("1", with(note("C", "1"), `<lyric><text>темен</text></lyric>`)+note("D", "1")))))
	if moved.CER() != 0 || moved.Syllables.Match != 0 {
		t.Errorf("moved: CER %v syllables %+v", moved.CER(), moved.Syllables)
	}
}

func TestMusicErrors(t *testing.T) {
	valid := score(part("P1", bar("1", note("C", "1"))))
	for name, broken := range map[string]string{
		"no parts": score(""), "broken": `<score-partwise>`,
		"no duration": strings.Replace(valid, `<duration>1</duration>`, "", 1),
		"no pitch":    score(part("P1", bar("1", `<note><duration>1</duration></note>`))),
	} {
		if _, err := EvaluateMusic(fixture(t, broken), fixture(t, valid)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	if (Count{}).F1() != 1 || (&MusicReport{TextErrors: 3}).CER() != 1 {
		t.Error("empty denominators")
	}
}

func TestMusicReportAdd(t *testing.T) {
	x := score(part("P1", bar("1", with(note("C", "1"), `<lyric><text>да</text></lyric>`)+note("D", "1"))))
	y := score(part("P1", bar("1", with(note("C", "1"), `<lyric><text>до</text></lyric>`)+note("E", "1"))))
	sum := &MusicReport{}
	sum.Add(music(t, x, x))
	sum.Add(music(t, y, x))
	want(t, "notes", sum.Notes, 3, 4, 4)
	want(t, "measures", sum.Measures, 1, 2, 2)
	want(t, "syllables", sum.Syllables, 1, 2, 2)
	if got := sum.CER(); got != 0.25 {
		t.Errorf("CER = %v, want 0.25", got)
	}
}

func TestMusicSkipsCueAndReadsUnpitched(t *testing.T) {
	drum := `<note><unpitched><display-step>C</display-step><display-octave>5</display-octave></unpitched><duration>1</duration></note>`
	x := score(part("P1", bar("1", drum+strings.Replace(note("C", "1"), "<note>", "<note><cue/>", 1))))
	want(t, "notes", music(t, x, x).Notes, 1, 1, 1)
}

func TestSetDiagnostic(t *testing.T) {
	dir := t.TempDir()
	expect := func(part string) {
		t.Helper()
		if got := SetDiagnostic(dir); !strings.Contains(got, part) {
			t.Errorf("%q does not contain %q", got, part)
		}
	}
	add := func(path string) {
		t.Helper()
		path = filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	expect("missing")
	add("scores/notes.txt")
	expect("no PDF")
	add("scores/a.pdf")
	expect("missing")
	add("ground_truth/b.musicxml")
	expect("no matching")
	add("ground_truth/a.xml")
	expect("not run")
}
