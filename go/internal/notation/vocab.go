package notation

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// Служебные токены.
const (
	Pad = iota
	BOS
	EOS
)

const (
	tokBar, tokStaff, tokBrace, tokVoice            = "M", "S", "B", "V"
	tokNote, tokRest, tokBarRest, tokSpace, tokTail = "n", "r", "mr", "sp", "end"
	tokTie, tokDot, tokText, tokHyphen, tokExtend   = "tie", "dot", "/t", "/-", "ext"
	tokUp, tokDown                                  = "x-", "x+"
	tokRepeat, tokEnding, tokEndingStop, tokBarFerm = "|:", "volta", "volta/", "bferm"
	tokMetro                                        = "mm"
	maxPos                                          = 22
	maxVerse                                        = 12
)

var (
	typeNames = []string{"maxima", "long", "breve", "whole", "half", "quarter", "eighth", "16th", "32nd", "64th", "128th", "256th"}
	// Отношения групп: сначала встречающиеся в корпусе, затем обычные соседние.
	tuplets = strings.Fields("2:1 2:3 3:1 3:2 3:4 4:2 4:3 4:6 5:2 5:3 5:4 5:6 5:8 6:4 6:5 6:8 7:1 7:2 7:4 7:6 7:8 8:2 8:3 8:6 9:4 9:6 9:8 " +
		"10:4 10:8 10:12 11:4 11:6 11:8 11:12 12:8 13:8 13:12 14:8 15:8 16:8 17:16 18:4 18:16 19:16 20:16 21:16 22:16 24:16 35:16")
	clefs       = strings.Fields("G2 G2-1 G2+1 G2-2 G2+2 G1 F4 F4-1 F4+1 F3 F5 C1 C2 C3 C4 C5 percussion TAB")
	accidentals = map[string]int{"sharp": 1, "flat": -1, "natural": 0, "double-sharp": 2, "sharp-sharp": 2, "flat-flat": -2, "natural-sharp": 1, "natural-flat": -1}
	accNames    = strings.Fields("sharp flat natural double-sharp flat-flat natural-sharp natural-flat")
	shapes      = strings.Fields("x diamond triangle slash cross circle-x square none")
	barLines    = strings.Fields("regular light-light light-heavy heavy-light dashed dotted none repeat")
	dynamics    = strings.Fields("pppp ppp pp p mp mf f ff fff ffff sf sfz sffz sfp sfpp fp fz rf rfz pf n")
	// Знаки у ноты. Порядок в событии всегда такой, как здесь.
	eventMarks = strings.Fields("( ) staccato staccatissimo accent strong-accent tenuto detached-legato soft-accent fermata breath-mark caesura " +
		"trill-mark mordent inverted-mordent turn inverted-turn arpeggiate non-arpeggiate tr1 tr2 tr3 tr4 tra1 tra2 tra3 tra4 trz1 trz2 trz3 trz4")
	// Знаки перед нотой без текста и с текстом.
	plainMarks = strings.Fields("wedge< wedge> wedge/ ped ped/ segno coda ott8+ ott8- ott15+ ott15- ott/")
	textMarks  = strings.Fields("w reh ch")

	typeLength  = map[string]*big.Rat{}
	tupletRatio = map[string]*big.Rat{}
	ottavas     = map[string]int{"ott8+": 1, "ott8-": -1, "ott15+": 2, "ott15-": -2, "ott/": 0}

	// Vocabulary — все токены; номер токена — его место. Новые токены добавлять только в конец
	// соответствующей версии: сдвиг делает прежние веса непригодными.
	Vocabulary []string
	index      = map[string]int{}
	class      []tokenClass
)

type tokenClass uint8

const (
	clNone tokenClass = iota
	clStruct
	clClef
	clKey
	clTimeNum
	clTimeDen
	clTimeSym
	clType
	clTuplet
	clGrace
	clAcc
	clShape
	clPos
	clEventMark
	clPlainMark
	clDynamic
	clTextMark
	clVerse
	clLine
	clChar
)

// badTable — ошибки таблиц выше; тест требует, чтобы список был пуст.
var badTable []string

func init() {
	add := func(c tokenClass, tokens ...string) {
		for _, t := range tokens {
			if _, dup := index[t]; dup {
				badTable = append(badTable, "повтор "+t)
				continue
			}
			index[t] = len(Vocabulary)
			Vocabulary = append(Vocabulary, t)
			class = append(class, c)
		}
	}
	add(clNone, "<pad>", "<bos>", "<eos>")
	add(clStruct, tokBar, tokStaff, tokBrace, tokVoice, tokNote, tokRest, tokBarRest, tokSpace, tokTail,
		tokTie, tokDot, tokText, tokHyphen, tokExtend, tokUp, tokDown, tokRepeat, tokEnding, tokEndingStop, tokBarFerm, tokMetro)
	for _, c := range clefs {
		add(clClef, "c"+c)
	}
	for k := -7; k <= 7; k++ {
		add(clKey, "k"+strconv.Itoa(k))
	}
	for n := 1; n <= 64; n++ {
		add(clTimeNum, "tn"+strconv.Itoa(n))
	}
	for d := 1; d <= 64; d *= 2 {
		add(clTimeDen, "td"+strconv.Itoa(d))
	}
	add(clTimeSym, "common", "cut", "senza")
	length := big.NewRat(8, 1)
	for _, t := range typeNames {
		add(clType, "d"+t)
		typeLength["d"+t] = new(big.Rat).Set(length)
		length.Quo(length, big.NewRat(2, 1))
	}
	for _, t := range tuplets {
		add(clTuplet, "t"+t)
		var a, b int64
		if _, err := fmt.Sscanf(t, "%d:%d", &a, &b); err != nil {
			badTable = append(badTable, "группа "+t)
			continue
		}
		tupletRatio["t"+t] = big.NewRat(b, a)
	}
	add(clGrace, "g", "g/")
	for _, a := range accNames {
		add(clAcc, "a"+a)
	}
	for _, s := range shapes {
		add(clShape, "h"+s)
	}
	for p := -maxPos; p <= maxPos; p++ {
		add(clPos, "p"+strconv.Itoa(p))
	}
	add(clEventMark, eventMarks...)
	add(clPlainMark, plainMarks...)
	for _, d := range dynamics {
		add(clDynamic, "dyn"+d)
	}
	add(clTextMark, textMarks...)
	for v := 1; v <= maxVerse; v++ {
		add(clVerse, "ly"+strconv.Itoa(v))
	}
	for _, l := range barLines {
		add(clLine, "|"+l)
	}
	for _, r := range alphabet() {
		add(clChar, "'"+string(r))
	}
}

// alphabet — знаки текста в разложенной форме (NFD): буква и диакритика отдельно, поэтому
// ё, é, š, ů читаются одним и тем же набором надстрочных знаков.
func alphabet() []rune {
	var out []rune
	for r := rune(' '); r <= '~'; r++ {
		out = append(out, r)
	}
	for r := rune('А'); r <= 'я'; r++ {
		if r != 'Й' && r != 'й' {
			out = append(out, r)
		}
	}
	out = append(out, []rune("ЄєІіЂђЉљЊњЋћЏџЅѕЈјҐґѢѣѲѳѴѵѦѧѪѫѠѡѾѿѰѱѮѯѨѩѬѭꙊꙋꙖꙗ")...)
	out = append(out, []rune("ßÆæŒœØøŁłĐđÞþÐðıſĦħŊŋƏə")...)
	out = append(out, []rune("ΑΒΓΔΕΖΗΘΙΚΛΜΝΞΟΠΡΣΤΥΦΧΨΩαβγδεζηθικλμνξοπρσςτυφχψω")...)
	out = append(out, []rune("«»„“”‘’‚‹›–—…·¡¿°§©№‿♭♯♮𝄫𝄪")...)
	out = append(out, []rune("\u0300\u0301\u0302\u0303\u0304\u0306\u0307\u0308\u030a\u030b\u030c\u030f\u0311\u0313\u0314\u031b\u0323\u0326\u0327\u0328\u0331\u0342\u0345\u0483\u0484\u0485\u0486\u0487")...)
	return out
}

// ID — номер токена.
func ID(token string) (int, bool) { i, ok := index[token]; return i, ok }

// IDs переводит токены в номера, добавляя начало и конец.
func IDs(tokens []string) ([]int, error) {
	out := make([]int, 0, len(tokens)+2)
	out = append(out, BOS)
	for _, t := range tokens {
		i, ok := index[t]
		if !ok {
			return nil, fmt.Errorf("unknown token %q", t)
		}
		out = append(out, i)
	}
	return append(out, EOS), nil
}

// TimeLength — длина такта по токену размера ("3/4", "common", "cut"); без размера — целая.
func TimeLength(time string) *big.Rat {
	n, d, ok := strings.Cut(time, "/")
	a, errA := strconv.ParseInt(n, 10, 64)
	b, errB := strconv.ParseInt(d, 10, 64)
	if !ok || errA != nil || errB != nil || b == 0 {
		return big.NewRat(1, 1)
	}
	return big.NewRat(a, b)
}
