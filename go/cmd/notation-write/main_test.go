package main

import (
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	var out strings.Builder
	in := strings.Join([]string{"M", "S", "cG2", "k0", "tn4", "td4", "V", "n", "p0", "dwhole", "ly1", "'a", "' ", "'b", "/t", "|regular"}, "\n")
	if err := run(strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "<text>a b</text>") {
		t.Error(out.String())
	}
	if run(strings.NewReader("M\nM"), &out) == nil {
		t.Error("нужна ошибка")
	}
}
