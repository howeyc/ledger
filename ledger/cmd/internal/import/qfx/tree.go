package qfx

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// node is an OFX aggregate, which has children, or an element, which has text.
type node struct {
	name     string
	text     strings.Builder
	children []*node
	closed   bool // has an end tag
	line     int
}

// aggregates are the ones that are used here. Without an end tag their content
// would be missed.
var aggregates = map[string]bool{
	"OFX": true, "BANKTRANLIST": true, "STMTTRN": true,
	"BANKMSGSRSV1": true, "STMTTRNRS": true, "STMTRS": true, "BANKACCTFROM": true,
	"CREDITCARDMSGSRSV1": true, "CCSTMTTRNRS": true, "CCSTMTRS": true, "CCACCTFROM": true,
}

// parseTree reads the tags of an OFX document. In OFX 1.x (SGML) aggregates
// have an end tag, but elements do not need one. So a tag that is still open
// at the end of an aggregate was an element, and what follows it is next to it,
// not in it.
func parseTree(data []byte) (*node, error) {
	if !utf8.Valid(data) {
		data = decodeWindows1252(data)
	}
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.Strict = false // allows a single & in the text
	decoder.Entity = map[string]string{"nbsp": " "}
	decoder.CharsetReader = func(charset string, input io.Reader) (io.Reader, error) {
		switch strings.ToLower(charset) {
		case "windows-1252", "iso-8859-1", "us-ascii":
			return input, nil // is UTF-8 by now
		}
		return nil, fmt.Errorf("unsupported encoding %q", charset)
	}

	root := &node{}
	for {
		line, _ := decoder.InputPos()
		// RawToken does not check that start and end tags match
		token, err := decoder.RawToken()
		if err == nil {
			err = root.add(token, line)
		}
		if err == nil {
			continue
		}

		// Anything can follow a complete document
		var complete bool
		for _, child := range root.children {
			if child.name == "OFX" {
				if complete = child.closed; !complete {
					break
				}
			}
		}
		if complete {
			return root, nil
		}
		if err == io.EOF {
			err = errors.New("no complete OFX document, </OFX> is missing")
		}
		return nil, err
	}
}

// add adds a token to the document. Until the end tag of an aggregate, all
// that is in it is in the children of the document itself.
func (n *node) add(token xml.Token, line int) error {
	switch token := token.(type) {
	case xml.StartElement:
		n.children = append(n.children, &node{name: token.Name.Local, line: line})
	case xml.CharData:
		if len(n.children) > 0 {
			if last := n.children[len(n.children)-1]; !last.closed {
				last.text.Write(token)
			}
		}
	case xml.EndElement:
		for i := len(n.children) - 1; i >= 0; i-- {
			if child := n.children[i]; !child.closed && child.name == token.Name.Local {
				for _, inner := range n.children[i+1:] {
					if !inner.closed && aggregates[inner.name] {
						return fmt.Errorf("line %d: <%s> has no end tag", inner.line, inner.name)
					}
					child.children = append(child.children, inner)
				}
				child.closed = true
				n.children = n.children[:i+1]
				return nil
			}
		}
		return fmt.Errorf("line %d: unexpected </%s>", line, token.Name.Local)
	}
	return nil
}

// find returns the nodes at a path below n.
func (n *node) find(path ...string) []*node {
	if len(path) == 0 {
		return []*node{n}
	}
	var found []*node
	for _, child := range n.children {
		if child.name == path[0] {
			found = append(found, child.find(path[1:]...)...)
		}
	}
	return found
}

// value returns the text of a child, on a single line.
func (n *node) value(name string) string {
	var value string
	for _, child := range n.find(name) {
		value = child.text.String()
		if !child.closed {
			value = strings.TrimSpace(value)
		}
		if strings.ContainsAny(value, "\r\n") {
			value = strings.Join(strings.Fields(value), " ")
		}
	}
	return value
}

// windows1252 has the characters for the bytes 0x80 to 0x9F. The others are the
// same as in Unicode.
var windows1252 = []rune("€\uFFFD‚ƒ„…†‡ˆ‰Š‹Œ\uFFFDŽ\uFFFD\uFFFD‘’“”•–—˜™š›œ\uFFFDžŸ")

// decodeWindows1252 converts Windows-1252 to UTF-8. That is what OFX 1.x files
// have if it is not ASCII or UTF-8, and it includes ISO-8859-1.
func decodeWindows1252(data []byte) []byte {
	out := make([]byte, 0, len(data)+len(data)/8)
	for _, b := range data {
		r := rune(b)
		if b >= 0x80 && b <= 0x9F {
			r = windows1252[b-0x80]
		}
		out = utf8.AppendRune(out, r)
	}
	return out
}
