package readerdata

import (
	"reflect"
	"strings"
	"testing"

	"dieza-omr/internal/notation"
)

func TestKind(t *testing.T) {
	staff := func(braced ...bool) []notation.StaffInfo {
		out := make([]notation.StaffInfo, len(braced))
		for i, b := range braced {
			out[i].Braced = b
		}
		return out
	}
	note := notation.Event{Kind: notation.KindNote}
	sung := notation.Event{Kind: notation.KindNote, Lyrics: []notation.Lyric{{Verse: 1, Text: "а"}}}
	bars := func(e notation.Event, clef string) []notation.Bar {
		return []notation.Bar{{Staves: []notation.StaffBar{{Clef: clef, Voices: []notation.Voice{{e}}}}}}
	}
	for _, c := range []struct {
		name     string
		staves   []notation.StaffInfo
		event    notation.Event
		clef     string
		programs []int
		want     string
	}{
		{"мелодия", staff(false), note, "", nil, Melody},
		{"песня", staff(false), sung, "", nil, Song},
		{"фортепиано", staff(false, true), note, "", []int{0}, Piano},
		{"голос с фортепиано", staff(false, false, true), sung, "", nil, VoicePiano},
		{"хор", staff(false, false, false, false), sung, "", nil, Choir},
		{"гитара по инструменту", staff(false), note, "", []int{24}, Guitar},
		{"гитара по табулатуре", staff(false, false), note, "cTAB", nil, Guitar},
		{"гитара среди многих", staff(false, false, false), note, "", []int{24, 40, 41}, Ensemble},
		{"квартет", staff(false, false, false, false), note, "", []int{40, 40, 41, 42}, Ensemble},
		{"оркестр", staff(make([]bool, 12)...), note, "", nil, Orchestra},
	} {
		if got := Kind(&notation.Score{Staves: c.staves, Bars: bars(c.event, c.clef)}, c.programs); got != c.want {
			t.Errorf("%s: %s", c.name, got)
		}
	}
}

func TestCatalog(t *testing.T) {
	const head = "mxl,tracks,subset:deduplicated,subset:no_license_conflict,subset:valid_mxl_pdf\n"
	got, err := Catalog(strings.NewReader(head +
		"./mxl/a.mxl,0-24,True,True,True\n./mxl/b.mxl,0,False,True,True\n./mxl/c.mxl,NA,True,True,True\n"))
	want := []Entry{{"mxl/a.mxl", []int{0, 24}}, {Path: "mxl/c.mxl"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%v %v", got, err)
	}
	for name, text := range map[string]string{
		"пусто": "", "нет столбца": "mxl\nx\n", "обрыв строки": head + "a,b\n", "путь наружу": head + "../x,0,True,True,True\n",
	} {
		if _, err := Catalog(strings.NewReader(text)); err == nil {
			t.Errorf("%s: нужна ошибка", name)
		}
	}
}
