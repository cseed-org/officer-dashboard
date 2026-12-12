package pictures

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// Limits of an uploaded SVG. An icon needs far less; more is a drawing that should be a PNG.
const (
	MaxSVGBytes    = 200 * 1024
	maxSVGElements = 1000
	maxSVGDepth    = 40
)

const (
	svgSpace   = "http://www.w3.org/2000/svg"
	xlinkSpace = "http://www.w3.org/1999/xlink"
)

var (
	errSVGUnread = Error("This SVG couldn’t be read. Export it again, or upload a PNG")
	errSVGStyle  = Error("This SVG uses a style sheet, which isn’t kept. Export it with “presentation attributes”, or upload a PNG")
	errSVGEmpty  = Error("Nothing in this SVG can be used as an icon. Upload a PNG")
	errSVGLarge  = Error("This SVG is too detailed for an icon. Upload a PNG")
	errSVGSize   = Error("This SVG doesn’t say how big it is. Export it again, or upload a PNG")
)

// svgElements are the elements kept: shapes, groups, gradients, clips and masks. Anything else goes
// with all that is in it (script, style, foreignObject, image, use, text, filter, animation, and
// whatever SVG gains later). `use` goes because copies of copies can hang a browser.
var svgElements = map[string]bool{
	"svg": true, "g": true, "defs": true,
	"path": true, "rect": true, "circle": true, "ellipse": true, "line": true, "polyline": true, "polygon": true,
	"linearGradient": true, "radialGradient": true, "stop": true, "clipPath": true, "mask": true,
}

// svgGroups are only wrappers: what is in them is kept, in a <g>.
var svgGroups = map[string]bool{"a": true, "switch": true}

// svgHidden holds what is only drawn where something refers to it.
var svgHidden = map[string]bool{"defs": true, "linearGradient": true, "radialGradient": true, "clipPath": true, "mask": true}

var svgShapes = map[string]bool{"path": true, "rect": true, "circle": true, "ellipse": true, "line": true, "polyline": true, "polygon": true}

// What an attribute may say. None of these can hold an address, a quote, a bracket or a CSS escape,
// so a value that matches is harmless wherever a browser reads it.
var (
	svgID        = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,99}$`)
	svgLocalHref = regexp.MustCompile(`^#[A-Za-z_][A-Za-z0-9_.-]{0,99}$`)
	svgLocalURL  = regexp.MustCompile(`^url\(\s*["']?#([A-Za-z_][A-Za-z0-9_.-]{0,99})["']?\s*\)$`)
	svgPaint     = regexp.MustCompile(`^(#[0-9A-Fa-f]{3,8}|[A-Za-z]{3,30}|(rgb|rgba|hsl|hsla)\([0-9\s.,%/+-]*\))$`)
	svgNumbers   = regexp.MustCompile(`^[0-9\s.,%eE+-]+(px)?$`)
	svgPathData  = regexp.MustCompile(`^[MmZzLlHhVvCcSsQqTtAaEe0-9\s.,+-]+$`)
	svgTransform = regexp.MustCompile(`^((matrix|translate|scale|rotate|skewX|skewY)\s*\([0-9\s.,eE+-]*\)[\s,]*)+$`)
	svgWord      = regexp.MustCompile(`^[A-Za-z][A-Za-z\s-]{0,40}$`)
)

func oneOf(re *regexp.Regexp) func(string) (string, bool) {
	return func(v string) (string, bool) { return v, re.MatchString(v) }
}

func localURL(v string) (string, bool) {
	if m := svgLocalURL.FindStringSubmatch(v); m != nil {
		return "url(#" + m[1] + ")", true
	}
	return "", false
}

func paint(v string) (string, bool) {
	if u, ok := localURL(v); ok {
		return u, true
	}
	return v, svgPaint.MatchString(v)
}

type svgRule = func(string) (string, bool)

func rules(rule svgRule, names ...string) map[string]svgRule {
	m := map[string]svgRule{}
	for _, n := range names {
		m[n] = rule
	}
	return m
}

func merge(all ...map[string]svgRule) map[string]svgRule {
	m := map[string]svgRule{}
	for _, part := range all {
		for k, v := range part {
			m[k] = v
		}
	}
	return m
}

// svgStyles may be written as an attribute or inside style=""; both come out as attributes.
var svgStyles = merge(
	rules(paint, "fill", "stroke", "stop-color", "color"),
	rules(localURL, "clip-path", "mask"),
	rules(oneOf(svgNumbers), "opacity", "fill-opacity", "stroke-opacity", "stop-opacity", "stroke-width", "stroke-miterlimit", "stroke-dashoffset"),
	rules(func(v string) (string, bool) { return v, v == "none" || svgNumbers.MatchString(v) }, "stroke-dasharray"),
	rules(oneOf(svgWord), "fill-rule", "clip-rule", "stroke-linecap", "stroke-linejoin", "display", "visibility", "mask-type", "vector-effect"),
)

var svgAttributes = merge(svgStyles,
	rules(oneOf(svgID), "id"),
	rules(oneOf(svgLocalHref), "href"),
	rules(oneOf(svgPathData), "d"),
	rules(oneOf(svgTransform), "transform", "gradientTransform"),
	rules(oneOf(svgNumbers), "viewBox", "x", "y", "x1", "y1", "x2", "y2", "cx", "cy", "r", "rx", "ry", "fx", "fy", "fr", "width", "height", "points", "offset", "pathLength"),
	rules(oneOf(svgWord), "gradientUnits", "spreadMethod", "clipPathUnits", "maskUnits", "maskContentUnits", "preserveAspectRatio"),
)

// CleanSVG returns a new SVG with only the drawing of the one given: it is written again from the
// shapes, colours and positions that were understood, so a script, an event handler, a reference to
// another file or anything unknown is never copied. A file that can't be read, or has nothing to draw,
// is refused with an Error made for the person who uploaded it.
func CleanSVG(body []byte) ([]byte, error) {
	if len(body) > MaxSVGBytes {
		return nil, errSVGLarge
	}
	d := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(body, []byte("\xef\xbb\xbf"))))
	var out bytes.Buffer
	var open []string // the elements written and not closed yet
	seen, hidden, one := 0, 0, 0
	drawn, ended := false, false
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errSVGUnread
		}
		switch el := tok.(type) {
		case xml.StartElement:
			seen++
			if seen > maxSVGElements || len(open) >= maxSVGDepth {
				return nil, errSVGLarge
			}
			name := el.Name.Local
			ours := el.Name.Space == svgSpace || el.Name.Space == ""
			if len(open) == 0 {
				if ended || !ours || name != "svg" {
					return nil, errSVGUnread
				}
				box, ok := svgBox(el.Attr)
				if !ok {
					return nil, errSVGSize
				}
				fmt.Fprintf(&out, `<svg xmlns="%s" viewBox="%s"`, svgSpace, box)
				writeAttributes(&out, el.Attr, func(n string) bool { return svgStyles[n] != nil })
				out.WriteByte('>')
				open = append(open, name)
				continue
			}
			if ours && name == "style" {
				return nil, errSVGStyle
			}
			if ours && svgGroups[name] {
				name = "g"
				el.Attr = withoutHref(el.Attr)
			}
			if !ours || !svgElements[name] || name == "svg" {
				if err := d.Skip(); err != nil {
					return nil, errSVGUnread
				}
				continue
			}
			if svgHidden[name] {
				hidden++
			}
			if name == "clipPath" || name == "mask" {
				one++
			}
			drawn = drawn || (svgShapes[name] && hidden == 0)
			gradient := name == "linearGradient" || name == "radialGradient"
			out.WriteString("<" + name)
			writeAttributes(&out, el.Attr, func(n string) bool {
				switch n {
				case "href":
					return gradient
				case "clip-path", "mask":
					return one == 0 // a mask inside a mask multiplies the work
				case "viewBox", "preserveAspectRatio":
					return false
				}
				return true
			})
			out.WriteByte('>')
			open = append(open, name)
		case xml.EndElement:
			if len(open) == 0 {
				return nil, errSVGUnread
			}
			name := open[len(open)-1]
			open = open[:len(open)-1]
			out.WriteString("</" + name + ">")
			if svgHidden[name] {
				hidden--
			}
			if name == "clipPath" || name == "mask" {
				one--
			}
			ended = len(open) == 0
		case xml.CharData:
			if len(open) == 0 && len(bytes.TrimSpace(el)) > 0 {
				return nil, errSVGUnread
			}
		}
	}
	if !ended {
		return nil, errSVGUnread
	}
	if !drawn {
		return nil, errSVGEmpty
	}
	return out.Bytes(), nil
}

// svgBox is the drawing's own box: its viewBox, or one made from its width and height.
func svgBox(attrs []xml.Attr) (string, bool) {
	var width, height float64
	for _, a := range attrs {
		if a.Name.Space != "" {
			continue
		}
		switch a.Name.Local {
		case "viewBox":
			parts := strings.FieldsFunc(a.Value, func(r rune) bool { return r == ' ' || r == ',' || r == '\n' || r == '\r' || r == '\t' })
			if len(parts) != 4 || !svgNumbers.MatchString(a.Value) {
				return "", false
			}
			for i, p := range parts {
				if n, err := strconv.ParseFloat(p, 64); err != nil || (i > 1 && n <= 0) {
					return "", false
				}
			}
			return strings.Join(parts, " "), true
		case "width":
			width, _ = strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(a.Value), "px"), 64)
		case "height":
			height, _ = strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(a.Value), "px"), 64)
		}
	}
	if !(width > 0 && width < 1e6 && height > 0 && height < 1e6) {
		return "", false
	}
	return "0 0 " + strconv.FormatFloat(width, 'f', -1, 64) + " " + strconv.FormatFloat(height, 'f', -1, 64), true
}

func withoutHref(attrs []xml.Attr) []xml.Attr {
	var kept []xml.Attr
	for _, a := range attrs {
		if a.Name.Local != "href" {
			kept = append(kept, a)
		}
	}
	return kept
}

// writeAttributes writes the attributes that have a rule, are wanted here and say something harmless.
// What style="" says wins over the attribute of the same name, as it does in a browser.
func writeAttributes(out *bytes.Buffer, attrs []xml.Attr, wanted func(string) bool) {
	var names []string
	values := map[string]string{}
	keep := func(from map[string]svgRule, name, value string) {
		rule := from[name]
		if rule == nil || !wanted(name) {
			return
		}
		clean, ok := rule(strings.TrimSpace(value))
		if !ok {
			return
		}
		if _, again := values[name]; !again {
			names = append(names, name)
		}
		values[name] = clean
	}
	for _, a := range attrs {
		if a.Name.Space == "" || (a.Name.Local == "href" && (a.Name.Space == xlinkSpace || a.Name.Space == "xlink")) {
			keep(svgAttributes, a.Name.Local, a.Value)
		}
	}
	for _, a := range attrs {
		if a.Name.Space != "" || a.Name.Local != "style" {
			continue
		}
		for _, part := range strings.Split(a.Value, ";") {
			if name, value, ok := strings.Cut(part, ":"); ok {
				keep(svgStyles, strings.TrimSpace(name), value)
			}
		}
	}
	for _, n := range names {
		out.WriteString(" " + n + `="`)
		_ = xml.EscapeText(out, []byte(values[n]))
		out.WriteByte('"')
	}
}
