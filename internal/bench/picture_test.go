package bench

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"
)

// TestPicture рисует сцену трассировщика, чтобы посмотреть на неё глазами:
// KUZNYA_PICTURE=/tmp/x.png go test ./internal/bench -run Picture
func TestPicture(t *testing.T) {
	path := os.Getenv("KUZNYA_PICTURE")
	if path == "" {
		t.Skip("нужен KUZNYA_PICTURE")
	}
	s := traceScene()
	img := image.NewRGBA(image.Rect(0, 0, 640, 360))
	rays := uint64(0)
	for y := range 360 {
		for x := range 640 {
			c := v3{}
			const n = 16
			for k := range uint32(n) {
				r := rng(hash32(uint32(y*640+x)*n+k) | 1)
				c = c.add(tracePixel(s, float32(x), float32(y), &r, &rays))
			}
			g := func(v float32) uint8 { return uint8(min(sqrt32(v/n)*255, 255)) }
			img.Set(x, y, color.RGBA{g(c.x), g(c.y), g(c.z), 255})
		}
	}
	t.Logf("треугольников %d, узлов %d, лучей на пиксель %.2f", len(s.tris), len(s.nodes), float64(rays)/640/360/16)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
