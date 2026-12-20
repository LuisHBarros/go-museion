package metadata

import (
	"bytes"
	"encoding/xml"
	"strings"

	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// pdfXMP has the values of the Dublin Core and PRISM properties by their local
// name, such as "title". The default language comes first.
type pdfXMP map[string][]string

func (x pdfXMP) first(name string) string {
	for _, v := range x[name] {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func (x pdfXMP) add(name, value string, first bool) {
	if first {
		x[name] = append([]string{value}, x[name]...)
		return
	}
	x[name] = append(x[name], value)
}

// parsePDFXMP reads as far as the XML is well-formed.
func parsePDFXMP(data []byte) pdfXMP {
	p := pdfXMPParser{xmp: pdfXMP{}}
	dec := xml.NewDecoder(transform.NewReader(bytes.NewReader(data), unicode.BOMOverride(unicode.UTF8.NewDecoder())))
	dec.Strict = false
	for {
		token, err := dec.Token()
		if err != nil {
			return p.xmp
		}
		switch t := token.(type) {
		case xml.StartElement:
			p.start(t)
		case xml.CharData:
			p.text.Write(t)
		case xml.EndElement:
			p.end(t)
		}
	}
}

// pdfXMPParser handles the three forms of a property: an element with text, an
// element with a list of rdf:li, and an attribute of rdf:Description.
type pdfXMPParser struct {
	xmp       pdfXMP
	property  string // the open one, or ""
	isList    bool
	isDefault bool // the open rdf:li is in the default language
	text      strings.Builder
}

func (p *pdfXMPParser) start(t xml.StartElement) {
	switch {
	case p.property == "":
		p.property, p.isList = pdfXMPProperty(t.Name), false
		for _, a := range t.Attr {
			if name := pdfXMPProperty(a.Name); name != "" {
				p.xmp.add(name, a.Value, false)
			}
		}
	case t.Name.Local == "li":
		p.isList, p.isDefault = true, false
		for _, a := range t.Attr {
			if a.Name.Local == "lang" && a.Value == "x-default" {
				p.isDefault = true
			}
		}
	}
	p.text.Reset()
}

func (p *pdfXMPParser) end(t xml.EndElement) {
	switch {
	case p.property == "":
	case t.Name.Local == "li":
		p.xmp.add(p.property, p.text.String(), p.isDefault)
	case pdfXMPProperty(t.Name) == p.property:
		if !p.isList {
			p.xmp.add(p.property, p.text.String(), false)
		}
		p.property = ""
	}
	p.text.Reset()
}

func pdfXMPProperty(n xml.Name) string {
	if n.Space == "http://purl.org/dc/elements/1.1/" || n.Space == "dc" ||
		strings.HasPrefix(n.Space, "http://prismstandard.org/namespaces/") || n.Space == "prism" {
		return n.Local
	}
	return ""
}
