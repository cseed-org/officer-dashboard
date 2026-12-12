package pictures

import (
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"testing"
)

const open = `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 24 24">`

const shape = `<path d="M1 1h4z"/>`

// Whatever goes in, what comes out holds only these elements and none of these words.
func checkClean(t *testing.T, out string) {
	t.Helper()
	allowed := map[string]bool{}
	for name := range svgElements {
		allowed[name] = true
	}
	d := xml.NewDecoder(strings.NewReader(out))
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("not well-formed: %v\n%s", err, out)
		}
		switch el := tok.(type) {
		case xml.StartElement:
			if !allowed[el.Name.Local] {
				t.Errorf("kept <%s>: %s", el.Name.Local, out)
			}
			for _, a := range el.Attr {
				if strings.HasPrefix(strings.ToLower(a.Name.Local), "on") || a.Name.Local == "style" || a.Name.Local == "class" {
					t.Errorf("kept the attribute %s: %s", a.Name.Local, out)
				}
			}
		case xml.CharData, xml.Directive, xml.ProcInst, xml.Comment:
			t.Errorf("kept something that is not an element: %s", out)
		}
	}
	low := strings.ToLower(strings.ReplaceAll(out, `xmlns="http://www.w3.org/2000/svg"`, ""))
	for _, bad := range []string{"script", "javascript", "http", "data:", "//", "@import", "expression", "foreignobject", "<!", "<?", "alert", "evil", "\\"} {
		if strings.Contains(low, bad) {
			t.Errorf("%q survived: %s", bad, out)
		}
	}
}

func TestCleanSVGTakesTheDangerOutOfHostileFiles(t *testing.T) {
	for name, body := range map[string]string{
		"script":                    `<script>alert(1)</script>`,
		"script in CDATA":           `<script><![CDATA[alert(1)]]></script>`,
		"script from elsewhere":     `<script href="https://evil.example/x.js"/><script xlink:href="data:text/javascript,alert(1)"/>`,
		"script in another case":    `<SCRIPT>alert(1)</SCRIPT><ScRiPt>alert(1)</ScRiPt>`,
		"script in its own space":   `<x:script xmlns:x="http://www.w3.org/2000/svg">alert(1)</x:script>`,
		"HTML script":               `<h:script xmlns:h="http://www.w3.org/1999/xhtml">alert(1)</h:script>`,
		"HTML dressed as a path":    `<h:path xmlns:h="http://www.w3.org/1999/xhtml" d="M0 0" onload="alert(1)"/>`,
		"handlers":                  `<g onclick="alert(1)" ONLOAD="alert(1)" onmouseover="alert(1)"><rect width="1" height="1" onfocus="alert(1)"/></g>`,
		"handler in a namespace":    `<path xmlns:e="http://www.w3.org/2001/xml-events" e:onload="alert(1)" d="M0 0"/>`,
		"foreignObject":             `<foreignObject width="9" height="9"><body xmlns="http://www.w3.org/1999/xhtml"><iframe src="https://evil.example"/></body></foreignObject>`,
		"picture from elsewhere":    `<image href="https://evil.example/pixel.png"/><image xlink:href="//evil.example/p.png"/><feImage href="https://evil.example/p"/>`,
		"picture inside":            `<image href="data:image/svg+xml;base64,PHN2Zz4="/>`,
		"use from elsewhere":        `<use href="https://evil.example/a.svg#x"/><use xlink:href="data:image/svg+xml,x#x"/>`,
		"link":                      `<a href="javascript:alert(1)"><rect width="1" height="1"/></a><a xlink:href="https://evil.example"><circle r="1"/></a>`,
		"animation":                 `<animate attributeName="href" to="javascript:alert(1)"/><set attributeName="onload" to="alert(1)"/><animateTransform/><animateMotion/>`,
		"fill from elsewhere":       `<path d="M0 0" fill="url(https://evil.example/#a)"/><path d="M0 0" fill="url(//evil.example)" stroke="url(data:x)"/>`,
		"fill with an escape":       `<path d="M0 0" fill="u\72l(https://evil.example)"/>`,
		"mask from elsewhere":       `<path d="M0 0" mask="url(https://evil.example/#m)" clip-path="url('http://evil.example/#c')" filter="url(https://evil.example/#f)"/>`,
		"style from elsewhere":      `<path d="M0 0" style="fill:url(https://evil.example/a);background:url(//evil.example);behavior:url(x)"/>`,
		"style with an expression":  `<path d="M0 0" style="width:expression(alert(1));fill:red/*"/>`,
		"gradient from elsewhere":   `<linearGradient id="a" href="https://evil.example/#b"/><radialGradient id="b" xlink:href="javascript:alert(1)"/>`,
		"id that closes the markup": `<path id="&quot;&gt;&lt;script&gt;alert(1)&lt;/script&gt;" d="M0 0"/>`,
		"path data with markup":     `<path d="M0 0&quot; onload=&quot;alert(1)"/>`,
		"comment and instruction":   `<!-- <script>alert(1)</script> --><?xml-stylesheet href="https://evil.example/a.css"?>`,
		"words":                     `<text onclick="alert(1)">alert</text><title>evil</title><desc>evil</desc><metadata><script>alert(1)</script></metadata>`,
		"svg inside":                `<svg onload="alert(1)"><script>alert(1)</script></svg>`,
		"handler element":           `<handler xmlns="http://www.w3.org/2000/svg" type="text/javascript">alert(1)</handler><listener event="click"/>`,
	} {
		t.Run(name, func(t *testing.T) {
			out, err := CleanSVG([]byte(open + body + shape + `</svg>`))
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			checkClean(t, string(out))
			if !strings.Contains(string(out), `d="M1 1h4z"`) {
				t.Errorf("the harmless shape is gone: %s", out)
			}
		})
	}
	t.Run("handlers on the root", func(t *testing.T) {
		out, err := CleanSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 9 9" onload="alert(1)" style="background:url(https://evil.example)">` + shape + `</svg>`))
		if err != nil {
			t.Fatal(err)
		}
		checkClean(t, string(out))
	})
}

func TestCleanSVGRefusesWhatItCannotRead(t *testing.T) {
	for name, body := range map[string]string{
		"nothing":               ``,
		"not XML":               `hello`,
		"HTML":                  `<html><body><script>alert(1)</script></body></html>`,
		"svg of another space":  `<svg xmlns="http://www.w3.org/1999/xhtml" viewBox="0 0 1 1">` + shape + `</svg>`,
		"cut off":               open + shape,
		"entity":                `<!DOCTYPE svg [<!ENTITY x "<script>alert(1)</script>">]>` + open + `&x;` + shape + `</svg>`,
		"entity file":           `<!DOCTYPE svg [<!ENTITY x SYSTEM "file:///etc/passwd">]>` + open + `<path d="&x;"/></svg>`,
		"another alphabet":      `<?xml version="1.0" encoding="UTF-7"?>` + open + shape + `</svg>`,
		"a style sheet":         open + `<style>@import "https://evil.example/a.css";</style>` + shape + `</svg>`,
		"nothing left to draw":  open + `<script>alert(1)</script></svg>`,
		"only a hidden shape":   open + `<defs>` + shape + `</defs></svg>`,
		"no size":               `<svg xmlns="http://www.w3.org/2000/svg">` + shape + `</svg>`,
		"something after it":    open + shape + `</svg><script>alert(1)</script>`,
		"too many shapes":       open + strings.Repeat(shape, maxSVGElements+1) + `</svg>`,
		"too deep":              open + strings.Repeat(`<g>`, maxSVGDepth+1) + shape + strings.Repeat(`</g>`, maxSVGDepth+1) + `</svg>`,
		"too big":               open + shape + strings.Repeat(" ", MaxSVGBytes) + `</svg>`,
		"size that is not one":  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 0 0">` + shape + `</svg>`,
		"an attribute too many": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><path d="M0 0" d="M0 0" <script>`,
	} {
		t.Run(name, func(t *testing.T) {
			out, err := CleanSVG([]byte(body))
			var refused Error
			if !errors.As(err, &refused) {
				t.Fatalf("got %v, want it refused: %s", err, out)
			}
		})
	}
}

func TestCleanSVGKeepsTheDrawing(t *testing.T) {
	out, err := CleanSVG([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd">
<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="48px" height="24" fill="none">
 <defs>
  <linearGradient id="a" x1="0%" y1="0" x2="1" y2="0" gradientTransform="rotate(45) translate(1, -2)"><stop offset="0" stop-color="#FF0000"/><stop offset="1" style="stop-color:rgb(0, 10, 20);stop-opacity:.5"/></linearGradient>
  <linearGradient id="b" xlink:href="#a"/>
  <clipPath id="c"><rect width="24" height="24" rx="2"/></clipPath>
 </defs>
 <a href="https://example.org"><g clip-path="url(#c)" transform="matrix(1 0 0 1 0 0)">
  <path fill="url(#b)" fill-rule="evenodd" d="M1.5-2C3,4 5e-1 6 7 8z"/>
  <circle cx="12" cy="12" r="4" style="stroke: #0a0; stroke-width: 2px; font-family: Evil"/>
 </g></a>
</svg>`))
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, want := range []string{
		`viewBox="0 0 48 24"`, `fill="none"`, `<linearGradient id="a"`, `gradientTransform="rotate(45) translate(1, -2)"`, `stop-color="#FF0000"`,
		`stop-color="rgb(0, 10, 20)"`, `stop-opacity=".5"`, `href="#a"`, `<clipPath id="c">`, `clip-path="url(#c)"`, `fill="url(#b)"`,
		`d="M1.5-2C3,4 5e-1 6 7 8z"`, `stroke="#0a0"`, `stroke-width="2px"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("lost %s in %s", want, got)
		}
	}
	for _, bad := range []string{"example.org", "Evil", "DOCTYPE", "<a"} {
		if strings.Contains(got, bad) {
			t.Errorf("kept %s in %s", bad, got)
		}
	}
	again, err := CleanSVG(out)
	if err != nil || string(again) != got {
		t.Errorf("cleaning twice changed it: %v\n%s\n%s", err, got, again)
	}
}

// Masks and clips that use each other multiply what a browser draws: a few lines can hang a page.
func TestCleanSVGKeepsClipsAndMasksOneDeep(t *testing.T) {
	out, err := CleanSVG([]byte(open + `<mask id="a"><g mask="url(#b)"><rect width="9" height="9" clip-path="url(#c)"/></g></mask><mask id="b" mask="url(#a)">` + shape + `</mask><path mask="url(#a)" d="M1 1h4z"/></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(out), "url("); n != 1 {
		t.Errorf("%d references left, want the drawing's own: %s", n, out)
	}
}

func FuzzCleanSVG(f *testing.F) {
	f.Add(open + `<g onclick="alert(1)" style="fill:url(#a)">` + shape + `</g></svg>`)
	f.Fuzz(func(t *testing.T, body string) {
		if out, err := CleanSVG([]byte(body)); err == nil {
			if _, err := CleanSVG(out); err != nil {
				t.Fatalf("its own result is refused: %v\n%s", err, out)
			}
		}
	})
}
