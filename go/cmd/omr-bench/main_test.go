package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const reference = `<score-partwise><part-list><score-part id="P1"><part-name>S</part-name></score-part></part-list><part id="P1"><measure number="1"><note><pitch><step>C</step><octave>4</octave></pitch><duration>1</duration></note></measure></part></score-partwise>`

func TestReuseScoresReadyResultAndCountsFailureAsZero(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "ref.musicxml"), reference)
	write(filepath.Join(out, "good.musicxml"), reference)
	write(filepath.Join(out, "broken.musicxml"), "<broken")
	set := filepath.Join(root, "set.json")
	write(set, `[{"id":"good","kind":"choir","reference":"ref.musicxml"},{"id":"broken","kind":"choir","reference":"ref.musicxml"}]`)

	var text bytes.Buffer
	if err := run(context.Background(), "unused", set, root, out, "", 2, true, &text); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(out, "results.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got []outcome
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got[0].Error != "" || got[0].Report.Measures.Match != 1 {
		t.Errorf("good = %+v", got[0])
	}
	if got[1].Error == "" || got[1].Report.Notes.Match != 0 || got[1].Report.Notes.Ref != 1 {
		t.Errorf("broken = %+v %+v", got[1], got[1].Report)
	}
	if !strings.Contains(text.String(), "ИТОГО choir") || !strings.Contains(text.String(), "1/2") {
		t.Errorf("table:\n%s", text.String())
	}
	if err := run(context.Background(), "unused", set, root, out, "none", 1, true, &text); err == nil {
		t.Error("empty selection must fail")
	}
}
