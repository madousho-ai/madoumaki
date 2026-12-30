package imaging

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"testing"
)

func TestFitBoundsLongestSideTo512(t *testing.T) {
	cases := []struct {
		name         string
		w, h         int
		wantW, wantH int
	}{
		{name: "landscape scales to 512 wide and rounds the height", w: 1000, h: 600, wantW: 512, wantH: 307},
		{name: "portrait scales to 512 tall and rounds the width", w: 600, h: 1000, wantW: 307, wantH: 512},
		{name: "a sliver keeps at least one pixel", w: 5000, h: 3, wantW: 512, wantH: 1},
		{name: "the short side rounds to nearest, not down", w: 1000, h: 3, wantW: 512, wantH: 2},
		{name: "an image already within the bound is unchanged", w: 300, h: 200, wantW: 300, wantH: 200},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, h := fit(tc.w, tc.h)
			if w != tc.wantW || h != tc.wantH {
				t.Errorf("fit(%d, %d) = (%d, %d), want (%d, %d)", tc.w, tc.h, w, h, tc.wantW, tc.wantH)
			}
		})
	}
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func decodePNG(t *testing.T, b []byte) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("png.Decode: %v", err)
	}
	return img
}

func rgbaAt(img image.Image, x, y int) color.RGBA {
	return color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
}

// halfTransparent is 600×300: the left half opaque red, the right half fully transparent. Its
// longest side exceeds 512, so Normalize has to rescale it.
func halfTransparent() image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, 600, 300))
	for y := range 300 {
		for x := range 300 {
			img.SetNRGBA(x, y, color.NRGBA{R: 255, A: 255})
		}
	}
	return img
}

func TestNormalizeKeepsTransparencyWhenScaling(t *testing.T) {
	out, st := Normalize(encodePNG(t, halfTransparent()))
	if st != StatusOK {
		t.Fatalf("status = %q, want %q", st, StatusOK)
	}
	if out.Width != 512 || out.Height != 256 {
		t.Fatalf("size = %d×%d, want 512×256", out.Width, out.Height)
	}
	img := decodePNG(t, out.PNG)
	cases := []struct {
		name string
		x, y int
		want color.RGBA
	}{
		{name: "the opaque half stays opaque red", x: 10, y: 128, want: color.RGBA{R: 255, A: 255}},
		{name: "the transparent half stays transparent", x: 500, y: 128, want: color.RGBA{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := rgbaAt(img, tc.x, tc.y); got != tc.want {
				t.Errorf("pixel (%d,%d) = %+v, want %+v", tc.x, tc.y, got, tc.want)
			}
		})
	}
}

func TestNormalizeRejects(t *testing.T) {
	cases := []struct {
		name  string
		input func(t *testing.T) []byte
		want  Status
	}{
		{
			name:  "an edge of 16385 pixels is too large",
			input: func(t *testing.T) []byte { return encodePNG(t, image.NewGray(image.Rect(0, 0, 16385, 1))) },
			want:  StatusTooLarge,
		},
		{
			name: "bytes that are no image fail to decode",
			input: func(*testing.T) []byte {
				return []byte{0x13, 0x37, 0xde, 0xad, 0xbe, 0xef, 0x00, 0x01, 0x02, 0x03, 0x04, 0x05}
			},
			want: StatusDecodeFailed,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, st := Normalize(tc.input(t))
			if st != tc.want {
				t.Errorf("status = %q, want %q", st, tc.want)
			}
			if out.PNG != nil || out.Width != 0 || out.Height != 0 {
				t.Errorf("image = %d×%d with %d bytes, want empty", out.Width, out.Height, len(out.PNG))
			}
		})
	}
}

func solidFrame(c color.Color) *image.Paletted {
	pal := color.Palette{color.RGBA{R: 255, A: 255}, color.RGBA{G: 255, A: 255}, color.RGBA{B: 255, A: 255}}
	f := image.NewPaletted(image.Rect(0, 0, 4, 4), pal)
	idx := uint8(pal.Index(c))
	for i := range f.Pix {
		f.Pix[i] = idx
	}
	return f
}

func TestFramesTakesFirstAndLast(t *testing.T) {
	red, green, blue := color.RGBA{R: 255, A: 255}, color.RGBA{G: 255, A: 255}, color.RGBA{B: 255, A: 255}
	var buf bytes.Buffer
	anim := &gif.GIF{
		Image: []*image.Paletted{solidFrame(red), solidFrame(green), solidFrame(blue)},
		Delay: []int{10, 10, 10},
	}
	if err := gif.EncodeAll(&buf, anim); err != nil {
		t.Fatalf("gif.EncodeAll: %v", err)
	}

	first, last, same, st := Frames(buf.Bytes())
	if st != StatusOK || same {
		t.Fatalf("Frames() status = %q, same = %v; want %q, false", st, same, StatusOK)
	}
	cases := []struct {
		name string
		img  Image
		want color.RGBA
	}{
		{name: "first frame is red", img: first, want: red},
		{name: "last frame is blue", img: last, want: blue},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.img.Width != 4 || tc.img.Height != 4 {
				t.Fatalf("size = %d×%d, want 4×4", tc.img.Width, tc.img.Height)
			}
			if got := rgbaAt(decodePNG(t, tc.img.PNG), 2, 2); got != tc.want {
				t.Errorf("pixel (2,2) = %+v, want %+v", got, tc.want)
			}
		})
	}
}
