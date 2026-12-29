// Command omr-bench прогоняет движок по закрытому набору реальных страниц и сравнивает результат
// с эталонами (evaluate.EvaluateMusic).
//
//	omr-bench -engine bin/probev36 -set testsets/closed.json -out DIR [-only id,id] [-jobs N]
//
// Движок — программа вида `engine out.musicxml page1.png ...`; так старый и новый движок
// измеряются одинаково. Страницы готовятся как в worker: PDF → серый PNG 300 dpi.
// Неудача движка не пропускается: произведение входит в итог с нулём совпадений.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"dieza-omr/internal/evaluate"
	"dieza-omr/internal/media"
)

type piece struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Scan      string `json:"scan"`
	Pages     []int  `json:"pages"`
	Reference string `json:"reference"`
	Note      string `json:"note,omitempty"`
}

type outcome struct {
	ID      string                `json:"id"`
	Kind    string                `json:"kind"`
	Pages   int                   `json:"pages"`
	Seconds float64               `json:"seconds"`
	Error   string                `json:"error,omitempty"`
	Report  *evaluate.MusicReport `json:"report"`
}

const emptyScore = `<score-partwise><part-list><score-part id="P1"><part-name/></score-part></part-list><part id="P1"></part></score-partwise>`

func main() {
	engine := flag.String("engine", "", "программа распознавания: engine out.musicxml page.png ...")
	set := flag.String("set", "testsets/closed.json", "список произведений")
	root := flag.String("root", ".", "корень, от которого заданы пути набора")
	out := flag.String("out", "", "каталог результатов")
	only := flag.String("only", "", "только эти id, через запятую")
	reuse := flag.Bool("reuse", false, "не распознавать заново то, что уже лежит в -out (время не измеряется)")
	jobs := flag.Int("jobs", 1, "сколько произведений распознавать одновременно")
	flag.Parse()
	if *engine == "" || *out == "" || *jobs < 1 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, *engine, *set, *root, *out, *only, *jobs, *reuse, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, engine, set, root, out, only string, jobs int, reuse bool, w io.Writer) error {
	data, err := os.ReadFile(set)
	if err != nil {
		return fmt.Errorf("read set: %w", err)
	}
	var pieces []piece
	if err := json.Unmarshal(data, &pieces); err != nil {
		return fmt.Errorf("parse set %s: %w", set, err)
	}
	if only != "" {
		ids := strings.Split(only, ",")
		pieces = slices.DeleteFunc(pieces, func(p piece) bool { return !slices.Contains(ids, p.ID) })
	}
	if len(pieces) == 0 {
		return errors.New("в наборе нет произведений")
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return fmt.Errorf("create output: %w", err)
	}
	results := make([]outcome, len(pieces))
	errs := make([]error, len(pieces))
	slots := make(chan struct{}, jobs) // не больше jobs прогонов сразу
	var wg sync.WaitGroup
	for i, p := range pieces {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				errs[i] = ctx.Err()
				return
			}
			results[i], errs[i] = measure(ctx, engine, root, out, p, reuse)
			log.Printf("%s: %.0f с %s", p.ID, results[i].Seconds, results[i].Error)
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return err
	}
	body, err := json.MarshalIndent(results, "", " ")
	if err != nil {
		return fmt.Errorf("encode results: %w", err)
	}
	if err := os.WriteFile(filepath.Join(out, "results.json"), body, 0o644); err != nil {
		return fmt.Errorf("write results: %w", err)
	}
	return table(w, results)
}

// measure распознаёт одно произведение. Ошибка возвращается только при неисправном наборе
// (нет скана или эталона); сбой самого движка — это результат.
func measure(ctx context.Context, engine, root, out string, p piece, reuse bool) (outcome, error) {
	o := outcome{ID: p.ID, Kind: p.Kind, Pages: len(p.Pages)}
	dir, err := os.MkdirTemp("", "omr-bench-")
	if err != nil {
		return o, fmt.Errorf("%s: %w", p.ID, err)
	}
	defer os.RemoveAll(dir)
	result := filepath.Join(out, p.ID+".musicxml")
	if _, err := os.Stat(result); err == nil && reuse {
		return score(o, result, filepath.Join(root, p.Reference), dir, nil)
	}
	args := []string{result}
	for _, page := range p.Pages {
		png := filepath.Join(dir, fmt.Sprintf("p%d.png", page))
		if err := media.RenderPDFPage(ctx, filepath.Join(root, p.Scan), page, png, 300, true); err != nil {
			return o, fmt.Errorf("%s page %d: %w", p.ID, page, err)
		}
		args = append(args, png)
	}
	if err := os.Remove(result); err != nil && !os.IsNotExist(err) {
		return o, fmt.Errorf("%s: %w", p.ID, err)
	}
	started := time.Now()
	text, err := exec.CommandContext(ctx, engine, args...).CombinedOutput()
	o.Seconds = time.Since(started).Seconds()
	if err := os.WriteFile(filepath.Join(out, p.ID+".log"), text, 0o644); err != nil {
		return o, fmt.Errorf("%s: %w", p.ID, err)
	}
	if ctx.Err() != nil {
		return o, ctx.Err()
	}
	return score(o, result, filepath.Join(root, p.Reference), dir, err)
}

// score сравнивает результат с эталоном; при сбое движка сравнивает с эталоном пустую партитуру.
func score(o outcome, result, reference, dir string, failure error) (outcome, error) {
	if failure == nil {
		o.Report, failure = evaluate.EvaluateMusic(result, reference)
	}
	if failure == nil {
		return o, nil
	}
	o.Error = failure.Error()
	blank := filepath.Join(dir, "empty.musicxml")
	err := os.WriteFile(blank, []byte(emptyScore), 0o600)
	if err == nil {
		o.Report, err = evaluate.EvaluateMusic(blank, reference)
	}
	if err != nil {
		return o, fmt.Errorf("%s: %w", o.ID, err)
	}
	return o, nil
}

func table(w io.Writer, results []outcome) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "произведение\tтакты\tпо месту\tноты F1\tвысота+начало\tслоги F1\tCER\tлиги=\tлиги\tтональность\tразмер\tключи\tс/стр")
	totals := map[string]*evaluate.MusicReport{}
	seconds, pages := map[string]float64{}, map[string]int{}
	var kinds []string
	row := func(name string, r *evaluate.MusicReport, perPage float64) {
		fmt.Fprintf(tw, "%s\t%d/%d\t%d/%d\t%.3f\t%.3f\t%.3f\t%.3f\t%.3f\t%.3f\t%d/%d\t%d/%d\t%d/%d\t%.0f\n", name,
			r.Measures.Match, r.Measures.Ref, r.MeasuresInPlace.Match, r.MeasuresInPlace.Ref,
			r.Notes.F1(), r.PitchOnset.F1(), r.Syllables.F1(), r.CER(), r.Ties.F1(), r.Slurs.F1(),
			r.Keys.Match, r.Keys.Ref, r.Times.Match, r.Times.Ref, r.Clefs.Match, r.Clefs.Ref, perPage)
	}
	for _, o := range results {
		name := o.ID
		if o.Error != "" {
			name += " (сбой)"
		}
		row(name, o.Report, o.Seconds/float64(max(o.Pages, 1)))
		if totals[o.Kind] == nil {
			totals[o.Kind] = &evaluate.MusicReport{}
			kinds = append(kinds, o.Kind)
		}
		totals[o.Kind].Add(o.Report)
		seconds[o.Kind] += o.Seconds
		pages[o.Kind] += o.Pages
	}
	for _, k := range kinds {
		row("ИТОГО "+k, totals[k], seconds[k]/float64(max(pages[k], 1)))
	}
	return tw.Flush()
}
