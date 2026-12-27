package katsu2d

import (
	"image/color"
	"math"
	"math/bits"
	"testing"

	"github.com/edwinsyarief/teishoku"
)

func setupLightning200Scene(tb testing.TB, occCount int) (*teishoku.World, *LightingSystem, teishoku.Entity) {
	tb.Helper()
	w := teishoku.NewWorld(512)
	cam := &ActiveCamera{
		HasCamera:  true,
		Zoom:       1.0,
		Position:   V(700, 700),
		ViewBounds: NewRectangle(0, 0, 1400, 1400),
	}
	teishoku.AddResource(w.Resources(), cam)

	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.Color = color.RGBA{R: 12, G: 16, B: 28, A: 255}
	amb.DaylightFactor = 0.05

	ob := teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w)
	var ignoredEnt teishoku.Entity
	for i := 0; i < occCount; i++ {
		var cx, cy, r, shLen float64
		if i == 0 {
			// Overlap light center to exercise all-sector coverage.
			cx, cy, r = 702, 699, 10.0
		} else {
			// Golden-angle spread covering the 1386x1386 AABB around (700, 700).
			ang := float64(i) * 2.399963229728653
			dist := 55.0 + float64((i*79)%610)
			cx = 700.0 + math.Cos(ang)*dist
			cy = 700.0 + math.Sin(ang)*dist
			r = 8.0 + float64(i%7)*1.5
			if i%4 == 0 {
				shLen = 90.0 + float64(i%5)*40.0
			}
		}
		ent := ob.NewEntityWith(
			TransformComponent{Position: Point{X: cx, Y: cy}, Scale: Point{X: 1, Y: 1}},
			NewCircleOccluder(r, WithOccluderOpacity(0.9), WithOccluderShadowLength(shLen)),
		)
		if i == 17 {
			ignoredEnt = ent
		}
	}

	lb := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 700, Y: 700}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(693, color.RGBA{R: 220, G: 235, B: 255, A: 255},
			WithLightCastShadows(true),
			WithLightIntensity(2.0),
		),
	)

	ls := NewLightingSystem(WithLightingDownsample(0.5), WithLightingSyncAmbient(true))
	ls.Initialize(w)
	tb.Cleanup(func() { ls.Dispose() })
	return w, ls, ignoredEnt
}

func TestPointLightShadowFactorSector32x256Parity(t *testing.T) {
	// Verify lightSector32 agrees with atan2 across all 32 sectors and dense angles
	// (excluding exact boundary rays within 1e-10 rad, which appendCachedShadowLight pads by 1e-3 rad).
	sectorStep := (2.0 * math.Pi) / float64(lightSectorCount)
	for sec := 0; sec < lightSectorCount; sec++ {
		midAng := (float64(sec) + 0.5) * sectorStep
		if got := lightSector32(math.Cos(midAng), math.Sin(midAng)); got != sec {
			t.Fatalf("lightSector32(sector %d midpoint %.5f rad) = %d, want %d", sec, midAng, got, sec)
		}
	}
	for i := 0; i < 3600; i++ {
		ang := -math.Pi + float64(i)*(2.0*math.Pi/3600.0)
		scaled := ang * invLightSectorRad
		if math.Abs(scaled-math.Round(scaled)) < 1e-10 {
			continue
		}
		ux, uy := math.Cos(ang), math.Sin(ang)
		got := lightSector32(ux, uy)
		want := int(math.Floor(math.Atan2(uy, ux)*invLightSectorRad)) & (lightSectorCount - 1)
		if got != want {
			t.Fatalf("lightSector32(%.6f rad) = %d, want %d", ang, got, want)
		}
	}

	w, ls, ignoredEnt := setupLightning200Scene(t, 180)
	if !ls.ensureLightFrameValid(w) {
		t.Fatal("expected ensureLightFrameValid to succeed")
	}
	if len(ls.frameShadowLights) != 1 {
		t.Fatalf("expected 1 shadow light, got %d", len(ls.frameShadowLights))
	}
	lt := &ls.frameShadowLights[0]
	if lt.occCount != 180 || !lt.useSectorMask || lt.sectorWordCount != 3 {
		t.Fatalf("expected occCount=180, useSectorMask=true, sectorWordCount=3; got occCount=%d useSectorMask=%v words=%d",
			lt.occCount, lt.useSectorMask, lt.sectorWordCount)
	}

	totalBits := 0
	for sec := 0; sec < lightSectorCount; sec++ {
		for wIdx := uint8(0); wIdx < lt.sectorWordCount; wIdx++ {
			totalBits += bits.OnesCount64(lt.sectorMask[sec][wIdx])
		}
	}
	avgBits := float64(totalBits) / float64(lightSectorCount)
	t.Logf("180-occluder 32x256 sector mask: avg %.2f / 180 occluders per sector", avgBits)
	if avgBits >= 64.0 {
		t.Fatalf("expected 32-sector mask to prune 180 occluders sharply, got avg %.2f/sector", avgBits)
	}

	// Sample 400 grid points (20x20) covering the 1386x1386 lightning light AABB.
	var maskResults [400]float64
	var maskIgnoreResults [400]float64
	shadowed := 0
	idx := 0
	for gy := 0; gy < 20; gy++ {
		ry := 7.0 + float64(gy)*73.0
		for gx := 0; gx < 20; gx++ {
			rx := 7.0 + float64(gx)*73.0
			v := ls.PointLightShadowFactor(w, teishoku.Entity{}, rx, ry)
			maskResults[idx] = v
			maskIgnoreResults[idx] = ls.PointLightShadowFactor(w, ignoredEnt, rx, ry)
			if v < 0.999 {
				shadowed++
			}
			idx++
		}
	}
	if shadowed == 0 {
		t.Fatal("expected 180-occluder scene to produce shadowed samples")
	}

	// Force brute-force path on the exact same cached light and verify exact parity within 1e-9.
	lt.useSectorMask = false
	idx = 0
	for gy := 0; gy < 20; gy++ {
		ry := 7.0 + float64(gy)*73.0
		for gx := 0; gx < 20; gx++ {
			rx := 7.0 + float64(gx)*73.0
			want := ls.PointLightShadowFactor(w, teishoku.Entity{}, rx, ry)
			if math.Abs(maskResults[idx]-want) > 1e-9 {
				t.Fatalf("parity mismatch at (%.0f, %.0f): mask=%.12f brute=%.12f", rx, ry, maskResults[idx], want)
			}
			wantIgn := ls.PointLightShadowFactor(w, ignoredEnt, rx, ry)
			if math.Abs(maskIgnoreResults[idx]-wantIgn) > 1e-9 {
				t.Fatalf("ignoreEntity parity mismatch at (%.0f, %.0f): mask=%.12f brute=%.12f", rx, ry, maskIgnoreResults[idx], wantIgn)
			}
			idx++
		}
	}
	lt.useSectorMask = true

	// Verify 0 B/op, 0 allocs/op on PointLightShadowFactor steady state.
	if allocs := testing.AllocsPerRun(50, func() {
		_ = ls.PointLightShadowFactor(w, teishoku.Entity{}, 910, 820)
	}); allocs != 0 {
		t.Fatalf("expected 0 allocs in PointLightShadowFactor (32x256 mask), got %.1f", allocs)
	}
}

func TestBuildLightShadowsConservativeViewportCulling(t *testing.T) {
	ls := NewLightingSystem(WithLightingDownsample(1.0))
	lm := lightmapTransform{va: 1, vd: 1, scaleX: 1, scaleY: 1, lw: 480, lh: 270}
	light := NewPointLight2D(693, color.RGBA{R: 255, G: 255, B: 255, A: 255}, WithLightCastShadows(true))

	// 1. Off-screen circle casting AWAY from viewport [0..480, 0..270].
	ls.occludersBuf = []collectedOccluder{{
		shape:          OccluderCircle,
		cx:             600,
		cy:             135,
		radius:         12,
		opacity:        0.9,
		shadowSoftness: 1.0,
	}}
	ls.hasClipWorld = false
	ls.buildLightShadows(V(240, 135), 135, &light, V(1, 0), math.Pi, &lm, false, 0.0)
	if len(ls.shadowInds) == 0 {
		t.Fatal("expected shadow to be extruded when hasClipWorld=false")
	}

	ls.hasClipWorld = true
	ls.clipWorldMinX, ls.clipWorldMinY = 0, 0
	ls.clipWorldMaxX, ls.clipWorldMaxY = 480, 270
	ls.buildLightShadows(V(240, 135), 135, &light, V(1, 0), math.Pi, &lm, false, 0.0)
	if len(ls.shadowInds) != 0 {
		t.Fatalf("expected off-screen away-casting circle shadow to be culled, got %d inds", len(ls.shadowInds))
	}

	// 2. Off-screen circle casting INTO viewport [0..480, 0..270] from an off-screen light.
	ls.buildLightShadows(V(780, 135), 135, &light, V(1, 0), math.Pi, &lm, false, 0.0)
	if len(ls.shadowInds) == 0 {
		t.Fatal("expected off-screen circle shadow casting INTO viewport to be preserved")
	}

	// 3. Finite shadow barely ending outside viewport+32px vs reaching inside viewport+32px.
	ls.occludersBuf[0].shadowLength = 40
	ls.buildLightShadows(V(780, 135), 135, &light, V(1, 0), math.Pi, &lm, false, 0.0)
	if len(ls.shadowInds) != 0 {
		t.Fatalf("expected short off-screen finite shadow ending >32px outside viewport to be culled, got %d inds", len(ls.shadowInds))
	}
	ls.occludersBuf[0].shadowLength = 120
	ls.buildLightShadows(V(780, 135), 135, &light, V(1, 0), math.Pi, &lm, false, 0.0)
	if len(ls.shadowInds) == 0 {
		t.Fatal("expected finite off-screen shadow reaching into viewport margin to be preserved")
	}

	// 4. Degenerate viewport bounds disable culling conservatively.
	ls.occludersBuf[0].shadowLength = 40
	ls.clipWorldMinX, ls.clipWorldMaxX = 100, 100
	ls.buildLightShadows(V(780, 135), 135, &light, V(1, 0), math.Pi, &lm, false, 0.0)
	if len(ls.shadowInds) == 0 {
		t.Fatal("expected degenerate viewport bounds to disable culling")
	}

	// 5. Verify conservative bounding box encloses 100% of emitted shadow vertices across angles,
	//    softness, selfShadowPadding, and finite/infinite shadow lengths.
	softCases := []float64{0.25, 1.0, 4.0}
	padCases := []float64{-0.25, 0.0, 0.5}
	lenCases := []float64{0, 60, 200}
	for _, soft := range softCases {
		for _, ssp := range padCases {
			for _, shLen := range lenCases {
				for a := 0; a < 24; a++ {
					ang := float64(a) * (2.0 * math.Pi / 24.0)
					dist := 180.0
					lp := V(240, 135)
					occ := collectedOccluder{
						shape:             OccluderCircle,
						cx:                lp.X + math.Cos(ang)*dist,
						cy:                lp.Y + math.Sin(ang)*dist,
						radius:            14,
						opacity:           0.9,
						selfShadowPadding: ssp,
						shadowLength:      shLen,
						shadowSoftness:    soft,
					}
					ls.occludersBuf = []collectedOccluder{occ}
					ls.hasClipWorld = false
					ls.buildLightShadows(lp, lp.Y, &light, V(1, 0), math.Pi, &lm, true, 0.8)
					// Check that for every emitted vertex, a tiny 1x1 viewport around that vertex
					// is NEVER culled by isCircleShadowOutsideViewport.
					dx, dy := occ.cx-lp.X, occ.cy-lp.Y
					extrudeLen := math.Max(light.Radius*1.45, dist+occ.radius+light.Radius*0.5)
					for _, v := range ls.shadowVerts {
						vx, vy := float64(v.DstX), float64(v.DstY)
						if isCircleShadowOutsideViewport(&occ, lp, dx, dy, dist, extrudeLen, vx-0.5, vy-0.5, vx+0.5, vy+0.5) {
							t.Fatalf("culled visible shadow vertex (%.2f,%.2f) soft=%.2f ssp=%.2f shLen=%.0f ang=%.2f",
								vx, vy, soft, ssp, shLen, ang)
						}
					}
					for _, v := range ls.dayShadowVerts {
						vx, vy := float64(v.DstX), float64(v.DstY)
						if isCircleShadowOutsideViewport(&occ, lp, dx, dy, dist, extrudeLen, vx-0.5, vy-0.5, vx+0.5, vy+0.5) {
							t.Fatalf("culled visible daylight shadow vertex (%.2f,%.2f) soft=%.2f ssp=%.2f shLen=%.0f ang=%.2f",
								vx, vy, soft, ssp, shLen, ang)
						}
					}
				}
			}
		}
	}

	// 6. Verify 0 allocs in buildLightShadows with viewport culling active.
	ls.occludersBuf = []collectedOccluder{{
		shape:          OccluderCircle,
		cx:             600,
		cy:             135,
		radius:         12,
		opacity:        0.9,
		shadowSoftness: 1.0,
	}}
	ls.clipWorldMinX, ls.clipWorldMinY = 0, 0
	ls.clipWorldMaxX, ls.clipWorldMaxY = 480, 270
	ls.occludersBuf[0].shadowLength = 0
	if allocs := testing.AllocsPerRun(50, func() {
		ls.buildLightShadows(V(780, 135), 135, &light, V(1, 0), math.Pi, &lm, false, 0.0)
	}); allocs != 0 {
		t.Fatalf("expected 0 allocs in buildLightShadows with viewport culling, got %.1f", allocs)
	}
}

func BenchmarkPointLightShadowFactor200Occluders(b *testing.B) {
	w, ls, _ := setupLightning200Scene(b, 180)
	// Warm up frame caches.
	_ = ls.PointLightShadowFactor(w, teishoku.Entity{}, 760, 720)

	var pts [256]Vector
	for i := 0; i < 256; i++ {
		gx := i & 15
		gy := i >> 4
		pts[i] = V(60.0+float64(gx)*85.0, 60.0+float64(gy)*85.0)
	}

	var sink float64
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for p := 0; p < 256; p++ {
			sink += ls.PointLightShadowFactor(w, teishoku.Entity{}, pts[p].X, pts[p].Y)
		}
	}
	if sink < 0 {
		b.Fatalf("impossible negative sink: %v", sink)
	}
}
