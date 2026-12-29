// Command notation-check проверяет язык нот на корпусе: MusicXML → токены → MusicXML → сравнение.
//
//	notation-check [-v] файл|каталог ...
//
// Печатает, сколько файлов прошло круг без изменений, что язык не умеет записать и где круг не сошёлся.
package main

import (
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"dieza-omr/internal/evaluate"
	"dieza-omr/internal/notation"
)

type result struct {
	file   string
	err    error
	tokens int
	bars   int
	losses map[string]int
	issues []notation.Issue
	report *evaluate.MusicReport
}

func main() {
	verbose := flag.Bool("v", false, "печатать каждый файл, где круг не сошёлся")
	showIssues := flag.Bool("issues", false, "печатать каждое замечание валидатора")
	flag.Parse()
	var files []string
	for _, root := range flag.Args() {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && slices.Contains([]string{".xml", ".musicxml", ".mxl"}, strings.ToLower(filepath.Ext(path))) {
				files = append(files, path)
			}
			return err
		})
		if err != nil {
			log.Fatal(err)
		}
	}
	if len(files) == 0 {
		log.Fatal("нет файлов MusicXML")
	}
	dir, err := os.MkdirTemp("", "notation-check-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	results := make([]result, len(files))
	next := make(chan int)
	var wg sync.WaitGroup
	for worker := range max(runtime.NumCPU()/2, 1) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				results[i] = check(files[i], filepath.Join(dir, fmt.Sprint(worker)))
			}
		}()
	}
	for i := range files {
		next <- i
	}
	close(next)
	wg.Wait()

	total, losses := &evaluate.MusicReport{}, map[string]int{}
	exact, failed, tokens, bars := 0, 0, 0, 0
	issues, badBars := map[string]int{}, 0
	for _, r := range results {
		if r.err != nil {
			failed++
			fmt.Printf("ОШИБКА %s: %v\n", r.file, r.err)
			continue
		}
		tokens, bars = tokens+r.tokens, bars+r.bars
		for k, n := range r.losses {
			losses[k] += n
		}
		total.Add(r.report)
		last := -1
		for _, x := range r.issues {
			issues[x.Rule]++
			if x.Bar != last {
				last = x.Bar
				badBars++
			}
			if *showIssues {
				fmt.Printf("%s: %v\n", r.file, x)
			}
		}
		if same(r.report) {
			exact++
		} else if *verbose {
			fmt.Printf("%s: %s; потери: %v\n", r.file, differences(r.report), r.losses)
		}
	}
	fmt.Printf("файлов %d, без изменений %d, ошибок %d; тактов %d, токенов %d\n", len(files), exact, failed, bars, tokens)
	fmt.Printf("замечания валидатора: тактов %d %v\n", badBars, issues)
	fmt.Println("разошлось:", differences(total))
	for _, k := range notation.LossList(losses) {
		fmt.Printf("%8d  %s\n", losses[k], k)
	}
}

func check(file, tmp string) result {
	r := result{file: file}
	s, err := notation.ReadFile(file)
	if err != nil {
		r.err = err
		return r
	}
	write := func(s *notation.Score, name string) error {
		f, err := os.Create(name)
		if err != nil {
			return err
		}
		if err := s.Write(f); err != nil {
			f.Close()
			return err
		}
		return f.Close()
	}
	toks := s.Encode(0, len(s.Bars), notation.NewState(len(s.Staves)))
	r.tokens, r.bars, r.losses = len(toks), len(s.Bars), s.Losses
	back, _, err := notation.Decode(toks, nil)
	if err != nil {
		r.err = fmt.Errorf("decode: %w", err)
		return r
	}
	r.issues = back.Validate()
	// Эталон — исходный файл: так видны и потери чтения, а не только кодирования.
	original := file
	if strings.EqualFold(filepath.Ext(file), ".mxl") {
		data, err := notation.ReadXML(file)
		if err == nil {
			original = tmp + ".ref.musicxml"
			err = os.WriteFile(original, data, 0o600)
		}
		if err != nil {
			r.err = err
			return r
		}
	}
	if r.err = write(back, tmp+".out.musicxml"); r.err != nil {
		return r
	}
	r.report, r.err = evaluate.EvaluateMusic(tmp+".out.musicxml", original)
	return r
}

type named struct {
	name  string
	count evaluate.Count
}

func counts(r *evaluate.MusicReport) []named {
	return []named{{"ноты", r.Notes}, {"такты", r.Measures}, {"форшлаги", r.Graces}, {"лиги=", r.Ties}, {"лиги", r.Slurs},
		{"слоги", r.Syllables}, {"ключи", r.Clefs}, {"тональность", r.Keys}, {"размер", r.Times}}
}

func same(r *evaluate.MusicReport) bool { return differences(r) == "ничего" }

func differences(r *evaluate.MusicReport) string {
	var out []string
	for _, c := range counts(r) {
		if c.count.Match != c.count.Ref || c.count.Match != c.count.Got {
			out = append(out, fmt.Sprintf("%s %d/%d (есть %d)", c.name, c.count.Match, c.count.Ref, c.count.Got))
		}
	}
	if len(out) == 0 {
		return "ничего"
	}
	return strings.Join(out, ", ")
}
