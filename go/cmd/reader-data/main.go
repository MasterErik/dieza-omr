// Command reader-data собирает учебный набор модели чтения из MusicXML.
//
//	reader-data -out DIR -closed testsets/closed.json -root . [-pdmx PDMX.csv] каталог ...
//
// С -pdmx к каталогам добавляются отобранные по таблице файлы, лежащие рядом с ней. В DIR пишутся:
//
//	vocab.json          — словарь, номер токена = место в списке
//	pieces.jsonl.gz     — по строке на произведение: вид нот, деление, такты в токенах
//	musicxml/xx/<id>.musicxml.gz — то, что рисовать: записано из самих токенов, поэтому картинка и ответ совпадают
//	report.json         — что куда попало, что язык не записывает и какие файлы не прочитаны
//
// Повторы и произведения закрытого теста в набор не идут. Файлы читаются дважды и по одному:
// в памяти остаются только отпечатки, поэтому размер набора ограничен диском.
package main

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"dieza-omr/internal/notation"
	"dieza-omr/internal/readerdata"
)

type source struct {
	file     string
	programs []int
}

type piece struct {
	ID     string           `json:"id"`
	Kind   string           `json:"kind"`
	Split  string           `json:"split"`
	Staves int              `json:"staves"`
	Bars   []readerdata.Bar `json:"bars"`
}

type count struct {
	Pieces int `json:"pieces"`
	Bars   int `json:"bars"`
	Tokens int `json:"tokens"`
}

type report struct {
	Splits map[string]int               `json:"splits"`
	Kinds  map[string]map[string]*count `json:"kinds"` // деление → вид нот
	Losses map[string]int               `json:"losses"`
	Failed map[string]string            `json:"failed"`
}

func main() {
	out := flag.String("out", "", "каталог набора")
	closed := flag.String("closed", "testsets/closed.json", "описание закрытого теста")
	root := flag.String("root", ".", "каталог, от которого указаны пути закрытого теста")
	pdmx := flag.String("pdmx", "", "таблица PDMX.csv; файлы нот лежат рядом с ней")
	val := flag.Float64("val", 0.05, "доля произведений для проверки во время обучения")
	jobs := flag.Int("jobs", 4, "сколько файлов читать одновременно")
	limit := flag.Int("limit", 0, "взять только столько файлов, равномерно по списку; 0 — все")
	flag.Parse()
	if *out == "" || (flag.NArg() == 0 && *pdmx == "") || *jobs < 1 {
		log.Fatal("нужны -out и каталоги с MusicXML или -pdmx")
	}
	files, err := sources(flag.Args(), *pdmx)
	if err != nil {
		log.Fatal(err)
	}
	if *limit > 0 && *limit < len(files) {
		some := make([]source, *limit)
		for i := range some {
			some[i] = files[i*len(files) / *limit]
		}
		files = some
	}
	if err := run(*out, *closed, *root, *val, *jobs, files); err != nil {
		log.Fatal(err)
	}
}

func sources(dirs []string, pdmx string) ([]source, error) {
	var out []source
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && slices.Contains([]string{".xml", ".musicxml", ".mxl"}, strings.ToLower(filepath.Ext(path))) {
				out = append(out, source{file: path})
			}
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	if pdmx == "" {
		return out, nil
	}
	f, err := os.Open(pdmx)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := readerdata.Catalog(f)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		out = append(out, source{filepath.Join(filepath.Dir(pdmx), filepath.FromSlash(e.Path)), e.Programs})
	}
	return out, nil
}

func run(out, closedFile, root string, val float64, jobs int, files []source) error {
	secret, err := closedPrints(closedFile, root)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	rep := report{Splits: map[string]int{}, Kinds: map[string]map[string]*count{}, Losses: map[string]int{}, Failed: map[string]string{}}
	var mu sync.Mutex
	fail := func(file string, err error) {
		mu.Lock()
		defer mu.Unlock()
		rep.Failed[file] = err.Error()
	}
	step := progress(&mu, len(files))

	prints := make([]readerdata.Print, len(files))
	each(jobs, len(files), func(i int) {
		defer step("отпечатки")
		s, err := read(files[i].file)
		if err != nil {
			fail(files[i].file, err)
			return
		}
		prints[i] = readerdata.Fingerprint(s)
	})
	var items []readerdata.Item
	var kept []source
	for i, p := range prints {
		if p != nil {
			items = append(items, readerdata.Item{ID: id(files[i].file), Print: p})
			kept = append(kept, files[i])
		}
	}
	splits := readerdata.Split(items, secret, val)
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ID
		rep.Splits[splits[i]]++
	}
	items, prints = nil, nil // дальше нужна память под сами ноты

	w, err := newWriter(filepath.Join(out, "pieces.jsonl.gz"))
	if err != nil {
		return err
	}
	step = progress(&mu, len(kept))
	var fatal error
	each(jobs, len(kept), func(i int) {
		defer step("запись")
		if splits[i] != readerdata.Train && splits[i] != readerdata.Val {
			return
		}
		p, losses, err := convert(kept[i], ids[i], splits[i], out)
		if err != nil {
			fail(kept[i].file, err)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if err := w.enc.Encode(p); err != nil {
			fatal = errors.Join(fatal, err)
		}
		if rep.Kinds[p.Split] == nil {
			rep.Kinds[p.Split] = map[string]*count{}
		}
		c := rep.Kinds[p.Split][p.Kind]
		if c == nil {
			c = &count{}
			rep.Kinds[p.Split][p.Kind] = c
		}
		c.Pieces++
		c.Bars += len(p.Bars)
		for _, b := range p.Bars {
			c.Tokens += len(b.Tokens)
		}
		for k, n := range losses {
			rep.Losses[k] += n
		}
	})
	if err := errors.Join(fatal, w.close()); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(out, "vocab.json"), notation.Vocabulary); err != nil {
		return err
	}
	fmt.Printf("файлов %d, не прочитано %d, деление %v\n", len(files), len(rep.Failed), rep.Splits)
	for _, s := range []string{readerdata.Train, readerdata.Val} {
		for k, c := range rep.Kinds[s] {
			fmt.Printf("%-6s %-12s произведений %6d, тактов %8d, токенов %9d\n", s, k, c.Pieces, c.Bars, c.Tokens)
		}
	}
	return writeJSON(filepath.Join(out, "report.json"), rep)
}

// progress печатает ход работы каждые пять процентов.
func progress(mu *sync.Mutex, total int) func(string) {
	n := 0
	return func(what string) {
		mu.Lock()
		defer mu.Unlock()
		n++
		if every := max(total/20, 1); n%every == 0 {
			log.Printf("%s: %d из %d", what, n, total)
		}
	}
}

func each(jobs, n int, f func(i int)) {
	next := make(chan int)
	var wg sync.WaitGroup
	for range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				f(i)
			}
		}()
	}
	for i := range n {
		next <- i
	}
	close(next)
	wg.Wait()
}

func closedPrints(file, root string) ([]readerdata.Print, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var set []struct{ Reference string }
	if err := json.Unmarshal(data, &set); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	out := make([]readerdata.Print, len(set))
	for i, c := range set {
		s, err := notation.ReadFile(filepath.Join(root, c.Reference))
		if err != nil {
			return nil, fmt.Errorf("closed test: %w", err)
		}
		if out[i] = readerdata.Fingerprint(s); len(out[i]) == 0 {
			return nil, fmt.Errorf("closed test %s: пустой отпечаток, исключить копии нельзя", c.Reference)
		}
	}
	return out, nil
}

func id(file string) string {
	sum := sha256.Sum256([]byte(filepath.Base(filepath.Dir(file)) + "/" + filepath.Base(file)))
	return hex.EncodeToString(sum[:6])
}

// read читает чужой файл: сбой разбора не должен останавливать весь набор.
func read(file string) (s *notation.Score, err error) {
	defer func() {
		if r := recover(); r != nil {
			s, err = nil, fmt.Errorf("разбор сорвался: %v", r)
		}
	}()
	return notation.ReadFile(file)
}

func convert(src source, id, split, out string) (p *piece, losses map[string]int, err error) {
	defer func() {
		if r := recover(); r != nil {
			p, err = nil, fmt.Errorf("запись в токены сорвалась: %v", r)
		}
	}()
	s, err := notation.ReadFile(src.file)
	if err != nil {
		return nil, nil, err
	}
	p = &piece{ID: id, Kind: readerdata.Kind(s, src.programs), Split: split, Staves: len(s.Staves), Bars: readerdata.Bars(s)}
	return p, s.Losses, render(s, filepath.Join(out, "musicxml", id[:2], id+".musicxml.gz"))
}

// render пишет ноты после круга через токены: чего нет в токенах, того нет и на картинке.
func render(s *notation.Score, target string) error {
	back, _, err := notation.Decode(s.Encode(0, len(s.Bars), notation.NewState(len(s.Staves))), nil)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	f, err := os.Create(target)
	if err != nil {
		return err
	}
	z := gzip.NewWriter(f)
	return errors.Join(back.Write(z), z.Close(), f.Close())
}

type writer struct {
	f   *os.File
	z   *gzip.Writer
	enc *json.Encoder
}

func newWriter(file string) (*writer, error) {
	f, err := os.Create(file)
	if err != nil {
		return nil, err
	}
	z := gzip.NewWriter(f)
	enc := json.NewEncoder(z)
	enc.SetEscapeHTML(false)
	return &writer{f, z, enc}, nil
}

func (w *writer) close() error { return errors.Join(w.z.Close(), w.f.Close()) }

func writeJSON(file string, v any) error {
	data, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(file, data, 0o644)
}
