// Command notation-write переводит ответ модели чтения в MusicXML.
//
//	notation-write < tokens.txt > score.musicxml
//
// На входе по токену в строке: внутри токена текста может стоять пробел.
package main

import (
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	"dieza-omr/internal/notation"
)

func main() {
	if err := run(os.Stdin, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(r io.Reader, w io.Writer) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	tokens := strings.FieldsFunc(string(data), func(c rune) bool { return c == '\n' || c == '\t' })
	s, _, err := notation.Decode(tokens, nil)
	if err != nil {
		return fmt.Errorf("decode: %w", err)
	}
	return s.Write(w)
}
