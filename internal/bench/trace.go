package bench

import (
	"cmp"
	"math"
	"slices"
	"sync"
)

// Небольшой трассировщик путей: обход дерева объёмов, пересечение с
// треугольниками, отражения. По характеру вычислений он близок к рендеру
// Blender, по результатам которого построен каталог процессоров.
//
// Все произведения явно округляются до float32: без этого компилятор на
// arm64 вправе слить умножение со сложением, и ответы разных процессоров
// перестали бы совпадать побитово.

type v3 struct{ x, y, z float32 }

func (a v3) add(b v3) v3      { return v3{a.x + b.x, a.y + b.y, a.z + b.z} }
func (a v3) sub(b v3) v3      { return v3{a.x - b.x, a.y - b.y, a.z - b.z} }
func (a v3) mul(k float32) v3 { return v3{float32(a.x * k), float32(a.y * k), float32(a.z * k)} }
func (a v3) times(b v3) v3    { return v3{float32(a.x * b.x), float32(a.y * b.y), float32(a.z * b.z)} }
func (a v3) dot(b v3) float32 { return float32(a.x*b.x) + float32(a.y*b.y) + float32(a.z*b.z) }
func (a v3) cross(b v3) v3 {
	return v3{float32(a.y*b.z) - float32(a.z*b.y), float32(a.z*b.x) - float32(a.x*b.z), float32(a.x*b.y) - float32(a.y*b.x)}
}
func sqrt32(x float32) float32 { return float32(math.Sqrt(float64(x))) }
func (a v3) unit() v3          { return a.mul(1 / sqrt32(a.dot(a))) }
func (a v3) at(i int) float32 {
	switch i {
	case 0:
		return a.x
	case 1:
		return a.y
	}
	return a.z
}

type tri struct {
	a, e1, e2, n v3
	mat          int32
}

type node struct {
	lo, hi v3
	// Лист: count > 0, first — номер первого треугольника. Иначе first —
	// номер правого потомка, левый лежит следом за узлом.
	first, count int32
}

type scene struct {
	tris  []tri
	nodes []node
}

func hash32(x uint32) uint32 {
	x ^= x >> 16
	x *= 0x7feb352d
	x ^= x >> 15
	x *= 0x846ca68b
	return x ^ x>>16
}

func unitFloat(x uint32) float32 { return float32(x>>8) * (1.0 / (1 << 24)) }

// traceScene строит сцену один раз: рельеф и полтора десятка сфер.
var traceScene = sync.OnceValue(func() *scene {
	s := &scene{}
	addTri := func(a, b, c v3, mat int32) {
		e1, e2 := b.sub(a), c.sub(a)
		s.tris = append(s.tris, tri{a, e1, e2, e1.cross(e2).unit(), mat})
	}
	const grid = 72
	h := func(i, j int) v3 {
		bump := unitFloat(hash32(uint32(i*7919 + j*104729 + 1)))
		return v3{float32((float32(i) - grid/2) * 0.25), float32(bump * 0.18), float32((float32(j) - grid/2) * 0.25)}
	}
	for i := range grid {
		for j := range grid {
			a, b, c, d := h(i, j), h(i+1, j), h(i, j+1), h(i+1, j+1)
			addTri(a, c, b, 0)
			addTri(b, c, d, 0)
		}
	}
	// Икосаэдр, поделённый до сферы.
	const g = 1.618034
	verts := []v3{{-1, g, 0}, {1, g, 0}, {-1, -g, 0}, {1, -g, 0}, {0, -1, g}, {0, 1, g}, {0, -1, -g}, {0, 1, -g}, {g, 0, -1}, {g, 0, 1}, {-g, 0, -1}, {-g, 0, 1}}
	faces := [][3]int{{0, 11, 5}, {0, 5, 1}, {0, 1, 7}, {0, 7, 10}, {0, 10, 11}, {1, 5, 9}, {5, 11, 4}, {11, 10, 2}, {10, 7, 6}, {7, 1, 8},
		{3, 9, 4}, {3, 4, 2}, {3, 2, 6}, {3, 6, 8}, {3, 8, 9}, {4, 9, 5}, {2, 4, 11}, {6, 2, 10}, {8, 6, 7}, {9, 8, 1}}
	ball := make([][3]v3, 0, 1280)
	for _, f := range faces {
		ball = append(ball, [3]v3{verts[f[0]].unit(), verts[f[1]].unit(), verts[f[2]].unit()})
	}
	for range 3 {
		var next [][3]v3
		for _, t := range ball {
			ab, bc, ca := t[0].add(t[1]).unit(), t[1].add(t[2]).unit(), t[2].add(t[0]).unit()
			next = append(next, [3]v3{t[0], ab, ca}, [3]v3{t[1], bc, ab}, [3]v3{t[2], ca, bc}, [3]v3{ab, bc, ca})
		}
		ball = next
	}
	for k := range 15 {
		r := func(n uint32) float32 { return unitFloat(hash32(uint32(k)*31 + n)) }
		c := v3{float32((r(1) - 0.5) * 9), 0.5 + float32(r(2)*1.6), float32((r(3) - 0.5) * 9)}
		rad := 0.45 + float32(r(4)*0.6)
		for _, t := range ball {
			addTri(c.add(t[0].mul(rad)), c.add(t[1].mul(rad)), c.add(t[2].mul(rad)), int32(1+k%4))
		}
	}
	s.build()
	return s
})

func minV(a, b v3) v3 { return v3{min(a.x, b.x), min(a.y, b.y), min(a.z, b.z)} }
func maxV(a, b v3) v3 { return v3{max(a.x, b.x), max(a.y, b.y), max(a.z, b.z)} }

// build делит треугольники пополам вдоль самой длинной стороны.
func (s *scene) build() {
	type ref struct {
		t      tri
		lo, hi v3
		c      v3
	}
	refs := make([]ref, len(s.tris))
	for i, t := range s.tris {
		b, c := t.a.add(t.e1), t.a.add(t.e2)
		lo, hi := minV(t.a, minV(b, c)), maxV(t.a, maxV(b, c))
		refs[i] = ref{t, lo, hi, lo.add(hi).mul(0.5)}
	}
	var rec func(lo, hi int)
	rec = func(from, to int) {
		inf := float32(math.Inf(1))
		n := node{lo: v3{inf, inf, inf}, hi: v3{-inf, -inf, -inf}}
		cl, ch := n.lo, n.hi
		for _, r := range refs[from:to] {
			n.lo, n.hi = minV(n.lo, r.lo), maxV(n.hi, r.hi)
			cl, ch = minV(cl, r.c), maxV(ch, r.c)
		}
		me := len(s.nodes)
		s.nodes = append(s.nodes, n)
		if to-from <= 4 {
			s.nodes[me].first, s.nodes[me].count = int32(from), int32(to-from)
			return
		}
		d, axis := ch.sub(cl), 0
		if d.y > d.x {
			axis = 1
		}
		if d.z > max(d.x, d.y) {
			axis = 2
		}
		slices.SortStableFunc(refs[from:to], func(a, b ref) int { return cmp.Compare(a.c.at(axis), b.c.at(axis)) })
		mid := (from + to) / 2
		rec(from, mid)
		s.nodes[me].first = int32(len(s.nodes))
		rec(mid, to)
	}
	rec(0, len(refs))
	for i, r := range refs {
		s.tris[i] = r.t
	}
}

// hit находит ближайшее пересечение луча со сценой.
func (s *scene) hit(o, d v3, far float32, rays *uint64) (float32, int32) {
	*rays++
	inv := v3{1 / d.x, 1 / d.y, 1 / d.z}
	var stack [48]int32
	sp, at := 0, int32(0)
	best := int32(-1)
	for {
		n := &s.nodes[at]
		x0, x1 := float32((n.lo.x-o.x)*inv.x), float32((n.hi.x-o.x)*inv.x)
		y0, y1 := float32((n.lo.y-o.y)*inv.y), float32((n.hi.y-o.y)*inv.y)
		z0, z1 := float32((n.lo.z-o.z)*inv.z), float32((n.hi.z-o.z)*inv.z)
		if x0 > x1 {
			x0, x1 = x1, x0
		}
		if y0 > y1 {
			y0, y1 = y1, y0
		}
		if z0 > z1 {
			z0, z1 = z1, z0
		}
		in, out := x0, x1
		if y0 > in {
			in = y0
		}
		if z0 > in {
			in = z0
		}
		if y1 < out {
			out = y1
		}
		if z1 < out {
			out = z1
		}
		if in <= out && out > 0 && in < far {
			if n.count == 0 {
				stack[sp] = n.first
				sp++
				at++
				continue
			}
			for i := n.first; i < n.first+n.count; i++ {
				t := &s.tris[i]
				p := d.cross(t.e2)
				det := t.e1.dot(p)
				if det > -1e-9 && det < 1e-9 {
					continue
				}
				k := 1 / det
				q := o.sub(t.a)
				u := float32(q.dot(p) * k)
				if u < 0 || u > 1 {
					continue
				}
				r := q.cross(t.e1)
				v := float32(d.dot(r) * k)
				if v < 0 || u+v > 1 {
					continue
				}
				if h := float32(t.e2.dot(r) * k); h > 1e-3 && h < far {
					far, best = h, i
				}
			}
		}
		if sp == 0 {
			return far, best
		}
		sp--
		at = stack[sp]
	}
}

type rng uint32

func (r *rng) next() float32 {
	x := uint32(*r)
	x ^= x << 13
	x ^= x >> 17
	x ^= x << 5
	*r = rng(x)
	return unitFloat(x)
}

// ball возвращает точку внутри единичного шара. Синусы здесь не годятся: их
// младшие разряды зависят от процессора.
func (r *rng) ball() v3 {
	for {
		p := v3{2*r.next() - 1, 2*r.next() - 1, 2*r.next() - 1}
		if l := p.dot(p); l < 1 && l > 1e-6 {
			return p
		}
	}
}

var matColor = [5]v3{{0.62, 0.6, 0.55}, {0.8, 0.35, 0.2}, {0.9, 0.9, 0.92}, {0.25, 0.5, 0.8}, {0.85, 0.7, 0.3}}

const traceTile = 24 // сторона плитки в пикселях

// tracePixel прослеживает один путь света через точку кадра 640×360.
func tracePixel(s *scene, x, y float32, r *rng, rays *uint64) v3 {
	const width = 640
	eye := v3{7.5, 3.6, 7.5}
	fwd := v3{0, 0.7, 0}.sub(eye).unit()
	right := fwd.cross(v3{0, 1, 0}).unit()
	up := right.cross(fwd)
	sun := v3{0.45, 0.8, 0.25}.unit()
	sx := float32((x+r.next())/width*2) - 1
	sy := 0.5625 - float32((y+r.next())/width*2)
	o, d := eye, fwd.add(right.mul(sx*0.6)).add(up.mul(sy*0.6)).unit()
	col, thr := v3{}, v3{1, 1, 1}
	for bounce := range 5 {
		t, i := s.hit(o, d, 1e9, rays)
		if i < 0 {
			k := 0.5 * (d.y + 1)
			return col.add(thr.times(v3{0.9, 0.92, 0.95}.mul(1 - k).add(v3{0.35, 0.55, 0.95}.mul(k))))
		}
		tr := &s.tris[i]
		n := tr.n
		if n.dot(d) > 0 {
			n = n.mul(-1)
		}
		p := o.add(d.mul(t)).add(n.mul(1e-3))
		thr = thr.times(matColor[tr.mat])
		if tr.mat == 2 { // зеркало
			d = d.sub(n.mul(2 * d.dot(n)))
		} else {
			if c := n.dot(sun); c > 0 {
				if _, b := s.hit(p, sun, 1e9, rays); b < 0 {
					col = col.add(thr.mul(float32(c * 1.4)))
				}
			}
			d = n.add(r.ball().unit())
			if d.dot(d) < 1e-6 {
				d = n
			}
			d = d.unit()
		}
		o = p
		if bounce > 2 {
			k := max(thr.x, max(thr.y, thr.z))
			if r.next() > k {
				break
			}
			thr = thr.mul(1 / k)
		}
	}
	return col
}

// traceBlock считает одну из 64 плиток кадра и возвращает отпечаток её
// цветов и число лучей.
func traceBlock(s *scene, tile uint32) (uint64, uint64) {
	h, rays := uint64(14695981039346656037), uint64(0)
	x0, y0 := tile%8*80+28, tile/8%8*45+10
	for py := range uint32(traceTile) {
		for px := range uint32(traceTile) {
			r := rng(hash32(tile*4096+py*traceTile+px) | 1)
			c := tracePixel(s, float32(x0+px), float32(y0+py), &r, &rays)
			h = (h ^ uint64(math.Float32bits(c.x))) * 1099511628211
			h = (h ^ uint64(math.Float32bits(c.y))) * 1099511628211
			h = (h ^ uint64(math.Float32bits(c.z))) * 1099511628211
		}
	}
	return h, rays
}
