package readerdata

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"

	"dieza-omr/internal/notation"
)

// Виды нот, по которым считают состав набора.
const (
	Melody     = "melody"      // один стан без слов
	Song       = "song"        // один стан со словами
	Piano      = "piano"       // одна партия на двух и более станах
	VoicePiano = "voice-piano" // слова и партия на двух станах
	Choir      = "choir"       // слова, несколько станов без аккомпанемента
	Guitar     = "guitar"
	Ensemble   = "ensemble"
	Orchestra  = "orchestra"
)

const orchestraParts = 10

// Kind определяет вид нот. programs — инструменты General MIDI с нуля, если известны.
func Kind(s *notation.Score, programs []int) string {
	parts, braced := len(s.Staves), 0
	for _, st := range s.Staves {
		if st.Braced {
			parts--
			braced++
		}
	}
	lyrics, tab := hasLyrics(s), false
	for _, b := range s.Bars {
		for _, st := range b.Staves {
			tab = tab || strings.HasSuffix(st.Clef, "TAB")
		}
	}
	for _, p := range programs {
		tab = tab || (p >= 24 && p <= 31 && parts <= 2)
	}
	switch {
	case tab && parts <= 2:
		return Guitar
	case parts >= orchestraParts:
		return Orchestra
	case len(s.Staves) == 1 && lyrics:
		return Song
	case len(s.Staves) == 1:
		return Melody
	case lyrics && braced > 0 && parts > 1:
		return VoicePiano
	case lyrics:
		return Choir
	case parts == 1:
		return Piano
	}
	return Ensemble
}

func hasLyrics(s *notation.Score) bool {
	for _, b := range s.Bars {
		for _, st := range b.Staves {
			for _, v := range st.Voices {
				for _, e := range v {
					if len(e.Lyrics) > 0 {
						return true
					}
				}
			}
		}
	}
	return false
}

// Entry — произведение каталога PDMX.
type Entry struct {
	Path     string // путь к .mxl внутри набора
	Programs []int
}

// Catalog читает таблицу PDMX и оставляет произведения без повторов, чьи файлы целы.
func Catalog(r io.Reader) ([]Entry, error) {
	c := csv.NewReader(r)
	c.LazyQuotes = true
	head, err := c.Read()
	if err != nil {
		return nil, fmt.Errorf("catalog header: %w", err)
	}
	col := map[string]int{}
	for i, h := range head {
		col[h] = i
	}
	need := []string{"subset:deduplicated", "subset:no_license_conflict", "subset:valid_mxl_pdf"}
	for _, n := range append([]string{"mxl", "tracks"}, need...) {
		if _, ok := col[n]; !ok {
			return nil, fmt.Errorf("catalog has no column %q", n)
		}
	}
	var out []Entry
next:
	for {
		row, err := c.Read()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("catalog: %w", err)
		}
		for _, n := range need {
			if row[col[n]] != "True" {
				continue next
			}
		}
		file := path.Clean(row[col["mxl"]])
		if path.IsAbs(file) || strings.HasPrefix(file, "..") {
			return nil, fmt.Errorf("catalog path outside the set: %q", file)
		}
		e := Entry{Path: file}
		for _, t := range strings.Split(row[col["tracks"]], "-") {
			if n, err := strconv.Atoi(t); err == nil {
				e.Programs = append(e.Programs, n)
			}
		}
		out = append(out, e)
	}
}
