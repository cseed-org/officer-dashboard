package pictures

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func pngOf(t testing.TB, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// halves is red on the left and see-through on the right.
func halves(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w / 2 {
			img.SetNRGBA(x, y, color.NRGBA{R: 255, A: 255})
		}
	}
	return img
}

func near(t *testing.T, what string, got color.Color, want color.NRGBA) {
	t.Helper()
	g := color.NRGBAModel.Convert(got).(color.NRGBA)
	off := func(a, b uint8) bool { return int(a)-int(b) > 12 || int(b)-int(a) > 12 }
	if off(g.A, want.A) || (want.A > 0 && (off(g.R, want.R) || off(g.G, want.G) || off(g.B, want.B))) {
		t.Errorf("%s is %v, want about %v", what, g, want)
	}
}

func TestIconFitsAndStaysSeeThrough(t *testing.T) {
	p, err := Icon("image/png", pngOf(t, halves(900, 301)), 128)
	if err != nil {
		t.Fatal(err)
	}
	if p.MIME != "image/png" || p.Width != 128 || p.Height != 43 {
		t.Fatalf("%s %dx%d", p.MIME, p.Width, p.Height)
	}
	img, err := png.Decode(bytes.NewReader(p.Bytes))
	if err != nil {
		t.Fatal(err)
	}
	near(t, "left", img.At(10, 20), color.NRGBA{R: 255, A: 255})
	near(t, "the last row", img.At(10, 42), color.NRGBA{R: 255, A: 255})
	near(t, "right", img.At(120, 20), color.NRGBA{})
	// The edge is the same red, half there: never darkened by the see-through side.
	near(t, "edge", img.At(63, 20), color.NRGBA{R: 255, A: 255})
}

func TestASmallPictureIsNotMadeLarger(t *testing.T) {
	p, err := Icon("image/png", pngOf(t, halves(16, 10)), 128)
	if err != nil || p.Width != 16 || p.Height != 10 {
		t.Fatal(p.Width, p.Height, err)
	}
	thin, err := Icon("image/png", pngOf(t, halves(5000, 2)), 128)
	if err != nil || thin.Width != 128 || thin.Height != 1 {
		t.Fatal(thin.Width, thin.Height, err)
	}
}

func TestPhotoIsAJPGOnWhite(t *testing.T) {
	p, err := Photo("image/png", pngOf(t, halves(3000, 1500)), 1920)
	if err != nil {
		t.Fatal(err)
	}
	if p.MIME != "image/jpeg" || p.Width != 1920 || p.Height != 960 {
		t.Fatalf("%s %dx%d", p.MIME, p.Width, p.Height)
	}
	img, err := jpeg.Decode(bytes.NewReader(p.Bytes))
	if err != nil {
		t.Fatal(err)
	}
	near(t, "left", img.At(100, 500), color.NRGBA{R: 254, A: 255})
	near(t, "right", img.At(1800, 500), color.NRGBA{R: 255, G: 255, B: 255, A: 255})
}

// exifJPG is a JPG with a red left half, a camera orientation and a place in its EXIF.
func exifJPG(t testing.TB, turn uint16, order binary.ByteOrder) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 80, 40))
	for y := range 40 {
		for x := range 80 {
			img.Set(x, y, color.RGBA{B: 255, A: 255})
			if x < 40 {
				img.Set(x, y, color.RGBA{R: 255, A: 255})
			}
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	mark := "II"
	if order == binary.BigEndian {
		mark = "MM"
	}
	exif := append([]byte("Exif\x00\x00"+mark), make([]byte, 6+2+12)...)
	tiff := exif[6:]
	order.PutUint16(tiff[2:], 42)
	order.PutUint32(tiff[4:], 8)
	order.PutUint16(tiff[8:], 1)
	order.PutUint16(tiff[10:], 0x0112)
	order.PutUint16(tiff[12:], 3)
	order.PutUint32(tiff[14:], 1)
	order.PutUint16(tiff[18:], turn)
	exif = append(exif, "GPS 47.65 -122.30"...)
	head := []byte{0xff, 0xd8, 0xff, 0xe1, 0, 0}
	binary.BigEndian.PutUint16(head[4:], uint16(len(exif)+2))
	return append(append(head, exif...), b.Bytes()[2:]...)
}

func TestAPhonePhotoIsTurnedUprightAndForgetsWhereItWasTaken(t *testing.T) {
	red, blue := color.NRGBA{R: 254, A: 255}, color.NRGBA{B: 254, A: 255}
	for turn, want := range map[uint16]struct {
		w, h        int
		first, last color.NRGBA // the top left and bottom right
	}{
		0: {80, 40, red, blue}, 1: {80, 40, red, blue}, 2: {80, 40, blue, red}, 3: {80, 40, blue, red}, 4: {80, 40, red, blue},
		5: {40, 80, red, blue}, 6: {40, 80, red, blue}, 7: {40, 80, blue, red}, 8: {40, 80, blue, red}, 9: {80, 40, red, blue},
	} {
		for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
			p, err := Photo("image/jpeg", exifJPG(t, turn, order), 1920)
			if err != nil {
				t.Fatal(turn, err)
			}
			if p.Width != want.w || p.Height != want.h {
				t.Fatalf("orientation %d is %dx%d", turn, p.Width, p.Height)
			}
			img, err := jpeg.Decode(bytes.NewReader(p.Bytes))
			if err != nil {
				t.Fatal(err)
			}
			near(t, "top left", img.At(5, 5), want.first)
			near(t, "bottom right", img.At(want.w-6, want.h-6), want.last)
			if bytes.Contains(p.Bytes, []byte("GPS")) || bytes.Contains(p.Bytes, []byte("Exif")) {
				t.Fatal("the photo still says where it was taken")
			}
		}
	}
}

func TestWebPIsRead(t *testing.T) {
	// 1x1, lossy.
	body, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
	if err != nil {
		t.Fatal(err)
	}
	if p, err := Icon("image/webp", body, 128); err != nil || p.MIME != "image/png" || p.Width != 1 {
		t.Fatal(p, err)
	}
}

// claims is a PNG of a few bytes that says it is w by h.
func claims(w, h uint32, depth, kind byte) []byte {
	head := make([]byte, 17)
	copy(head, "IHDR")
	binary.BigEndian.PutUint32(head[4:], w)
	binary.BigEndian.PutUint32(head[8:], h)
	head[12], head[13] = depth, kind
	b := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0d"), head...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(head))
}

func TestAPictureThatWouldFillTheMemoryIsRefusedUnread(t *testing.T) {
	for name, body := range map[string][]byte{
		"a huge claim":        claims(60000, 60000, 8, 2),
		"the largest claim":   claims(1<<31-1, 1<<31-1, 1, 0),
		"many deep pixels":    claims(6000, 5000, 16, 6),
		"a 100-megapixel PNG": claims(10000, 10000, 8, 2),
	} {
		_, err := Photo("image/png", body, 1920)
		if !errors.Is(err, errPixels) && !errors.Is(err, errSide) && !errors.Is(err, errUnread) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Photo("image/png", claims(10000, 10000, 8, 2), 1920); !errors.Is(err, errPixels) {
		t.Errorf("says %v, not that it is too large", err)
	}
}

// progressive is a grey progressive JPG, side by side pixels, with extra bytes before the marker that says
// it is progressive. The decoder skips them.
func progressive(side int, extra ...byte) []byte {
	part := func(marker byte, p ...byte) []byte {
		return append([]byte{0xff, marker, byte((len(p) + 2) >> 8), byte(len(p) + 2)}, p...)
	}
	b := append([]byte{0xff, 0xd8}, part(0xdb, append([]byte{0}, bytes.Repeat([]byte{1}, 64)...)...)...)
	b = append(b, extra...)
	b = append(b, part(0xc2, 8, byte(side>>8), byte(side), byte(side>>8), byte(side), 3, 1, 0x11, 0, 2, 0x11, 0, 3, 0x11, 0)...)
	b = append(b, part(0xc4, append([]byte{0, 1}, make([]byte, 16)...)...)...) // one code: no change
	b = append(b, part(0xda, 3, 1, 0, 2, 0, 3, 0, 0, 0, 0)...)
	blocks := (side + 7) / 8
	b = append(b, make([]byte, (blocks*blocks*3+7)/8)...)
	return append(b, 0xff, 0xd9)
}

// A progressive JPG takes four times the memory of another, and can't hide that it is one.
func TestAProgressiveJPGIsCountedAsOneWhateverIsBeforeItsMarker(t *testing.T) {
	for name, extra := range map[string][]byte{"nothing": nil, "a stray byte": {0}, "stray bytes": {1, 2, 0xff, 0, 3}, "padding": {0xff, 0xff}} {
		if p, err := Photo("image/jpeg", progressive(64, extra...), 1920); err != nil || p.Width != 64 {
			t.Errorf("%s: a small one is not read: %v", name, err)
		}
		if _, err := Photo("image/jpeg", progressive(7200, extra...), 1920); !errors.Is(err, errPixels) {
			t.Errorf("%s: a large one says %v, not that it is too large", name, err)
		}
	}
}

func TestWhatTakesMoreMemoryMayHaveFewerPixels(t *testing.T) {
	interlaced := func(depth byte) []byte {
		b := claims(6000, 5000, depth, 6)
		b[28] = 1
		binary.BigEndian.PutUint32(b[29:], crc32.ChecksumIEEE(b[12:29]))
		return b
	}
	// 6000 by 5000, and a lossless picture may follow whether or not it says it is see-through.
	webp := func(flags byte) []byte {
		return append([]byte("RIFF\x16\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00"), flags, 0, 0, 0, 0x6f, 0x17, 0, 0x87, 0x13, 0)
	}
	// Four colours, 6000 by 5000, up to the start of its picture.
	cmyk := []byte{0xff, 0xd8, 0xff, 0xc0, 0, 20, 8, 0x13, 0x88, 0x17, 0x70, 4, 1, 0x11, 0, 2, 0x11, 0, 3, 0x11, 0, 4, 0x11, 0, 0xff, 0xda, 0, 2}
	for name, c := range map[string]struct {
		mime string
		body []byte
		want error
	}{
		// This one has room, so it is read, and found to have nothing after its header.
		"a PNG":                 {"image/png", claims(6000, 5000, 8, 6), errUnread},
		"an interlaced PNG":     {"image/png", interlaced(8), errPixels},
		"a see-through WebP":    {"image/webp", webp(0x10), errPixels},
		"a WebP that says less": {"image/webp", webp(0), errPixels},
		"a JPG in CMYK":         {"image/jpeg", cmyk, errPixels},
	} {
		if _, err := Photo(c.mime, c.body, 1920); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

// In a picture of one row, that row is as large as the picture, and the reader and shrink hold three.
func TestAPictureWithAVeryLongSideIsRefusedUnread(t *testing.T) {
	jpg := []byte{0xff, 0xd8, 0xff, 0xc0, 0, 11, 8, 0, 1, 0x40, 1, 1, 1, 0x11, 0, 0xff, 0xda, 0, 2}         // 16385 by 1
	webp := append([]byte("RIFF\x16\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00"), 0, 0, 0, 0, 0, 0, 0, 0, 0x40, 0) // 1 by 16385
	for name, c := range map[string]struct {
		mime string
		body []byte
		want error
	}{
		// The first is how a file of 401 KB began that took over 600 MB to read.
		"a PNG of one row":       {"image/png", claims(52428800, 1, 8, 6), errSide},
		"a 16-bit one":           {"image/png", claims(26214400, 1, 16, 6), errSide},
		"a PNG of one column":    {"image/png", claims(1, 52428800, 8, 6), errSide},
		"a PNG just too wide":    {"image/png", claims(maxSide+1, 1, 8, 6), errSide},
		"a JPG just too wide":    {"image/jpeg", jpg, errSide},
		"a WebP just too high":   {"image/webp", webp, errSide},
		"the longest side taken": {"image/png", claims(maxSide, 1, 8, 6), errUnread}, // read, and nothing follows its header
	} {
		if _, err := Photo(c.mime, c.body, 1920); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if p, err := Photo("image/png", pngOf(t, halves(maxSide, 3)), 1920); err != nil || p.Width != 1920 {
		t.Errorf("a long picture that is whole: %v", err)
	}
}

func TestABrokenFileIsRefused(t *testing.T) {
	whole := pngOf(t, halves(50, 50))
	photo := exifJPG(t, 6, binary.BigEndian)
	for name, f := range map[string]struct {
		mime string
		body []byte
	}{
		"empty": {"image/png", nil}, "words": {"image/png", []byte("hello")}, "cut off": {"image/png", whole[:len(whole)/2]},
		"a PNG called a JPG": {"image/jpeg", whole}, "another kind": {"image/gif", whole}, "a cut photo": {"image/jpeg", photo[:40]},
		"a WebP with nothing in it": {"image/webp", []byte("RIFF\x04\x00\x00\x00WEBP")},
	} {
		var refused Error
		if _, err := Photo(f.mime, f.body, 1920); !errors.As(err, &refused) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Wherever a photo is cut, reading its header never goes past the end.
	for n := range photo {
		_ = jpegTurn(photo[:n])
	}
}

func BenchmarkPhoto24MP(b *testing.B) {
	img := image.NewRGBA(image.Rect(0, 0, 5712, 4284))
	for i := range img.Pix {
		img.Pix[i] = uint8(i*7 ^ i>>9)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 30}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Photo("image/jpeg", buf.Bytes(), 1920); err != nil {
			b.Fatal(err)
		}
	}
}
