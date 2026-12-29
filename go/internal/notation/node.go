package notation

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
)

// node — элемент XML. Дерево, а не структуры: порядок элементов такта в MusicXML значим.
type node struct {
	name string
	attr []xml.Attr
	text string
	kids []*node
}

func (n *node) get(name string) string {
	for _, a := range n.attr {
		if a.Name.Local == name {
			return strings.TrimSpace(a.Value)
		}
	}
	return ""
}

func (n *node) kid(name string) *node {
	for _, k := range n.kids {
		if k.name == name {
			return k
		}
	}
	return nil
}

func (n *node) all(name string) []*node {
	var out []*node
	for _, k := range n.kids {
		if k.name == name {
			out = append(out, k)
		}
	}
	return out
}

// str — текст вложенного элемента без крайних пробелов.
func (n *node) str(name string) string {
	if k := n.kid(name); k != nil {
		return strings.TrimSpace(k.text)
	}
	return ""
}

func (n *node) num(name string, fallback int) int {
	if v, err := strconv.Atoi(n.str(name)); err == nil {
		return v
	}
	return fallback
}

func parseXML(r io.Reader) (*node, error) {
	d := xml.NewDecoder(r)
	var stack []*node
	var root *node
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			if root == nil {
				return nil, errors.New("empty XML document")
			}
			return root, nil
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &node{name: t.Name.Local, attr: t.Copy().Attr}
			if len(stack) > 0 {
				p := stack[len(stack)-1]
				p.kids = append(p.kids, n)
			} else {
				root = n
			}
			stack = append(stack, n)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].text += string(t)
			}
		}
	}
}

// maxScoreBytes ограничивает распаковку .mxl: архив мог прийти откуда угодно.
const maxScoreBytes = 256 << 20

// ReadXML возвращает текст MusicXML, распаковывая .mxl.
func ReadXML(file string) ([]byte, error) {
	data, err := os.ReadFile(file)
	if err == nil && bytes.HasPrefix(data, []byte("PK")) {
		data, err = unpack(data)
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", file, err)
	}
	return data, nil
}

// ReadFile читает .musicxml, .xml или .mxl.
func ReadFile(file string) (*Score, error) {
	data, err := ReadXML(file)
	if err != nil {
		return nil, err
	}
	s, err := Read(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", file, err)
	}
	return s, nil
}

func unpack(data []byte) ([]byte, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	open := func(name string) ([]byte, error) {
		f, err := z.Open(name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return io.ReadAll(io.LimitReader(f, maxScoreBytes))
	}
	if c, err := open("META-INF/container.xml"); err == nil {
		if root, err := parseXML(bytes.NewReader(c)); err == nil {
			if files := root.kid("rootfiles"); files != nil && files.kid("rootfile") != nil {
				return open(files.kid("rootfile").get("full-path"))
			}
		}
	}
	for _, f := range z.File {
		if e := path.Ext(f.Name); !strings.HasPrefix(f.Name, "META-INF") && (e == ".xml" || e == ".musicxml") {
			return open(f.Name)
		}
	}
	return nil, errors.New("no score inside .mxl")
}
