package imaging

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
)

func outputFile(format string, b []byte) (File, error) {
	if len(b) == 0 || len(b) > 20<<20 {
		return File{}, errors.New("invalid_image_response")
	}
	mime := "image/" + format
	name := "lolo." + format
	switch format {
	case "svg":
		mime = "image/svg+xml"
		if !staticSVG(b) {
			return File{}, errors.New("invalid_static_svg")
		}
	case "jpeg", "png", "gif", "webp":
		if http.DetectContentType(b) != mime {
			return File{}, errors.New("image_output_format_mismatch")
		}
		if format == "jpeg" {
			name = "lolo.jpg"
		}
	default:
		return File{}, errors.New("unsupported_image_format")
	}
	return File{b, name, mime}, nil
}

const svgNS = "http://www.w3.org/2000/svg"
const svgTags = " svg g defs path rect circle ellipse line polyline polygon text tspan textPath title desc metadata symbol use clipPath mask pattern linearGradient radialGradient stop marker style filter feGaussianBlur feOffset feBlend feColorMatrix feComponentTransfer feFuncR feFuncG feFuncB feFuncA feMerge feMergeNode feComposite feFlood feTurbulence feDisplacementMap feDropShadow feMorphology feTile switch "

var localRef = regexp.MustCompile(`(?i)url\(\s*['"]?#[a-z0-9_.:-]+['"]?\s*\)`)
var cssFn = regexp.MustCompile(`(?i)([-a-z_0-9]+)\s*\(`)

func staticValue(s string) bool {
	if strings.ContainsAny(s, "\\@") || strings.Contains(s, "/*") {
		return false
	}
	if !strings.Contains(s, "(") {
		return true
	}
	const functions = " rgb rgba hsl hsla matrix translate scale rotate skewx skewy calc min max clamp "
	for _, m := range cssFn.FindAllStringSubmatch(localRef.ReplaceAllString(s, ""), -1) {
		if !strings.Contains(functions, " "+strings.ToLower(m[1])+" ") {
			return false
		}
	}
	return true
}

// Only static SVG primitives and local fragment references can be published on
// the raw-file origin. Validate the complete document without rewriting paths.
func staticSVG(data []byte) bool {
	d := xml.NewDecoder(bytes.NewReader(data))
	depth := 0
	seen := false
	inStyle := false
	var style strings.Builder
	for {
		t, err := d.Token()
		if err == io.EOF {
			return seen && depth == 0
		}
		if err != nil {
			return false
		}
		switch x := t.(type) {
		case xml.StartElement:
			if x.Name.Space != svgNS || !strings.Contains(svgTags, " "+x.Name.Local+" ") || inStyle {
				return false
			}
			if depth == 0 {
				if seen || x.Name.Local != "svg" {
					return false
				}
				seen = true
			}
			depth++
			for _, a := range x.Attr {
				if a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns") {
					continue
				}
				if a.Name.Space != "" && !(a.Name.Space == "http://www.w3.org/1999/xlink" && a.Name.Local == "href") && !(a.Name.Space == "http://www.w3.org/XML/1998/namespace" && (a.Name.Local == "space" || a.Name.Local == "lang")) {
					return false
				}
				if strings.HasPrefix(strings.ToLower(a.Name.Local), "on") || (a.Name.Local == "href" && !strings.HasPrefix(a.Value, "#")) || !staticValue(a.Value) {
					return false
				}
			}
			if x.Name.Local == "style" {
				inStyle = true
				style.Reset()
			}
		case xml.EndElement:
			if inStyle {
				if !staticValue(style.String()) {
					return false
				}
				inStyle = false
			}
			depth--
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(x)) != 0 {
				return false
			}
			if inStyle {
				style.Write(x)
			}
		case xml.ProcInst:
			if seen || x.Target != "xml" {
				return false
			}
		case xml.Directive:
			return false
		}
	}
}
