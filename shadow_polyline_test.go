package katsu2d

import (
	"image/color"
	"math"
	"testing"

	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

func TestContactCapsuleGeometryAndRotation(t *testing.T) {
	col := color.RGBA{R: 0, G: 0, B: 0, A: 255}
	cx, cy := 100.0, 200.0
	halfLen, radius := 24.0, 10.0

	sh := NewContactCapsuleShadow(halfLen, radius, math.Pi/6)
	if sh.Type != ShadowTypeContactCapsule || sh.RadiusX != halfLen || sh.RadiusY != radius || !approxEqual(sh.Rotation, math.Pi/6, 1e-9) {
		t.Fatalf("unexpected NewContactCapsuleShadow: %+v", sh)
	}
	if neg := NewContactCapsuleShadow(-5, -2, 0); neg.RadiusX != 0 || neg.RadiusY != 0 {
		t.Fatalf("expected negative capsule dimensions clamped to 0, got %+v", neg)
	}

	var v0 [8]ebiten.Vertex
	if !buildContactCapsuleVerticesOffset(&v0, cx, cy, halfLen, radius, 0, 0, 0, 64, 64, col, 0.5) {
		t.Fatal("expected buildContactCapsuleVerticesOffset to succeed at 0 rad")
	}
	if !approxEqual32(v0[0].DstX, float32(cx-halfLen-radius), 1e-4) || !approxEqual32(v0[0].DstY, float32(cy-radius), 1e-4) {
		t.Fatalf("unexpected v0[0]: (%f,%f)", v0[0].DstX, v0[0].DstY)
	}
	if !approxEqual32(v0[3].DstX, float32(cx+halfLen+radius), 1e-4) || !approxEqual32(v0[7].DstY, float32(cy+radius), 1e-4) {
		t.Fatalf("unexpected v0[3]/v0[7]: v3=(%f,%f) v7=(%f,%f)", v0[3].DstX, v0[3].DstY, v0[7].DstX, v0[7].DstY)
	}
	if v0[1].SrcX != 32 || v0[2].SrcX != 32 || v0[5].SrcX != 32 || v0[6].SrcX != 32 {
		t.Fatalf("expected center band SrcX=32, got %v,%v,%v,%v", v0[1].SrcX, v0[2].SrcX, v0[5].SrcX, v0[6].SrcX)
	}

	rot45 := math.Pi / 4
	var v45 [8]ebiten.Vertex
	if !buildContactCapsuleVerticesOffset(&v45, cx, cy, halfLen, radius, rot45, 0, 0, 64, 64, col, 0.5) {
		t.Fatal("expected buildContactCapsuleVerticesOffset to succeed at 45 deg")
	}
	midLeftX := 0.5 * float64(v45[0].DstX+v45[4].DstX)
	midLeftY := 0.5 * float64(v45[0].DstY+v45[4].DstY)
	midRightX := 0.5 * float64(v45[3].DstX+v45[7].DstX)
	midRightY := 0.5 * float64(v45[3].DstY+v45[7].DstY)
	if !approxEqual(math.Atan2(midRightY-midLeftY, midRightX-midLeftX), rot45, 1e-4) {
		t.Fatalf("expected 45 deg capsule axis")
	}
	if !approxEqual(math.Hypot(midRightX-midLeftX, midRightY-midLeftY), 2*(halfLen+radius), 1e-3) {
		t.Fatalf("unexpected rotated capsule span")
	}

	verts, inds := AppendContactCapsuleVerts(nil, nil, nil, cx, cy, 0, radius, rot45, col, 0.45)
	if len(verts) != 4 || len(inds) != 6 {
		t.Fatalf("expected 4 verts / 6 inds for halfLen=0 fallback, got %d/%d", len(verts), len(inds))
	}
	verts0, inds0 := AppendContactCapsuleVerts(nil, nil, nil, cx, cy, 10, 0, 0, col, 0.45)
	if len(verts0) != 0 || len(inds0) != 0 {
		t.Fatalf("expected no geometry for radius=0, got %d/%d", len(verts0), len(inds0))
	}
}

func TestAppendPolylineShadowVerts(t *testing.T) {
	col := color.RGBA{R: 0, G: 0, B: 0, A: 255}
	pts2 := []Vector{{X: 10, Y: 20}, {X: 50, Y: 20}}
	hw2 := []float64{6, 4}
	v, inds := AppendPolylineShadowVerts(nil, nil, nil, pts2, hw2, 5, -3, 1.5, col, 0.6)
	if len(v) != 12 || len(inds) != 18 {
		t.Fatalf("expected 12 verts / 18 inds for 2-point spine, got %d/%d", len(v), len(inds))
	}
	if v[0].SrcX != 32 || !approxEqual32(v[0].DstX, 15, 1e-4) || !approxEqual32(v[0].DstY, 8, 1e-4) {
		t.Fatalf("unexpected polyline start vertex: %+v", v[0])
	}

	ptsDup := []Vector{{X: 40, Y: 40}, {X: 40, Y: 40}}
	v, inds = AppendPolylineShadowVerts(v[:0], inds[:0], nil, ptsDup, hw2, 0, 0, 1.0, col, 0.5)
	if len(v) != 8 || len(inds) != 12 {
		t.Fatalf("expected zero-length segment skipped with 2 caps (8/12), got %d/%d", len(v), len(inds))
	}
}

func TestShadowRenderSystemContactAODrawerAndSoftnessBlur(t *testing.T) {
	w := teishoku.NewWorld(32)
	tm := NewTextureManager()
	teishoku.AddResource(w.Resources(), tm)

	lightEnt := teishoku.NewBuilder[ShadowLightComponent](w).NewEntityWith(
		NewShadowLightComponent(0.6, -0.7, 0.45, WithShadowLightSoftness(0.8)),
	)
	if got := teishoku.GetComponent[ShadowLightComponent](w, lightEnt).Softness; !approxEqual(got, 0.8, 1e-9) {
		t.Fatalf("expected Softness=0.8, got %.4f", got)
	}
	if clamped := NewShadowLightComponent(0, 0, 0.5, WithShadowLightSoftness(2.5)); clamped.Softness != 1.0 {
		t.Fatalf("expected Softness clamped to 1.0, got %.4f", clamped.Softness)
	}
	if clamped := NewShadowLightComponent(0, 0, 0.5, WithShadowLightSoftness(-1.0)); clamped.Softness != 0.0 {
		t.Fatalf("expected Softness clamped to 0.0, got %.4f", clamped.Softness)
	}

	shadowSys := NewShadowRenderSystem(
		WithShadowComposited(true),
		WithShadowBlur(2.0),
		WithShadowGlobalOpacity(0.45),
		WithShadowContactMinOpacity(0.28),
	)
	shadowSys.Initialize(w)
	defer shadowSys.Dispose()

	aoCalls := 0
	shadowSys.AddContactAODrawer(func(_ *teishoku.World, batch *BatchRenderer, _ *TextureManager, _ *ActiveCamera, _ ShadowLightComponent, _ bool) {
		aoCalls++
		var verts []ebiten.Vertex
		var inds []uint16
		verts, inds = AppendContactCapsuleVerts(verts, inds, nil, 64, 64, 14, 6, 0.25, color.RGBA{A: 255}, 0.8)
		batch.AddCustomMeshesWithBlend(verts, inds, ContactShadowTexture(), ShadowMaskBlend())
	})

	screen := ebiten.NewImage(160, 120)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()

	rdr.Begin(screen)
	shadowSys.Draw(w, rdr)
	if aoCalls != 1 {
		t.Fatalf("expected daytime ContactAODrawer once, got %d", aoCalls)
	}
	wantScaledBlur := float32(2.0 * (1.0 + 0.8*1.45) * defaultBlurDownsample)
	if !approxEqual32(shadowSys.cachedRadius, wantScaledBlur, 1e-4) {
		t.Fatalf("expected Softness-scaled blur radius %.4f, got %.4f", wantScaledBlur, shadowSys.cachedRadius)
	}

	shadowSys.SetGlobalOpacity(0.05)
	lt := teishoku.GetComponent[ShadowLightComponent](w, lightEnt)
	lt.Softness = 0
	rdr.Begin(screen)
	shadowSys.Draw(w, rdr)
	if aoCalls != 2 {
		t.Fatalf("expected night ContactAODrawer once, got %d", aoCalls)
	}
	wantBaseBlur := float32(2.0 * defaultBlurDownsample)
	if !approxEqual32(shadowSys.cachedRadius, wantBaseBlur, 1e-4) {
		t.Fatalf("expected unscaled blur radius %.4f when Softness=0, got %.4f", wantBaseBlur, shadowSys.cachedRadius)
	}

	shadowSys.SetGlobalOpacity(0.0)
	rdr.Begin(screen)
	shadowSys.Draw(w, rdr)
	if aoCalls != 3 {
		t.Fatalf("expected midnight ContactAODrawer once, got %d", aoCalls)
	}

	shadowSys.ClearContactAODrawers()
	rdr.Begin(screen)
	shadowSys.Draw(w, rdr)
	if aoCalls != 3 {
		t.Fatalf("expected ClearContactAODrawers to stop callbacks, got %d", aoCalls)
	}
}

func TestCapsuleAndPolylineZeroAllocs(t *testing.T) {
	col := color.RGBA{R: 0, G: 0, B: 0, A: 255}
	var geo ebiten.GeoM
	geo.Translate(12, -8)

	verts := make([]ebiten.Vertex, 0, 256)
	inds := make([]uint16, 0, 384)
	pts := []Vector{
		{X: 0, Y: 0}, {X: 8, Y: 2}, {X: 16, Y: -1}, {X: 24, Y: 3},
		{X: 32, Y: 1}, {X: 40, Y: -2}, {X: 48, Y: 0}, {X: 56, Y: 2},
	}
	hw := []float64{4, 5, 6, 6, 5, 4, 3, 2}

	if allocs := testing.AllocsPerRun(200, func() {
		verts, inds = AppendContactCapsuleVerts(verts[:0], inds[:0], &geo, 100, 100, 18, 7, 0.45, col, 0.5)
	}); allocs != 0 {
		t.Fatalf("AppendContactCapsuleVerts allocated %.2f allocs/run", allocs)
	}
	if allocs := testing.AllocsPerRun(200, func() {
		verts, inds = AppendPolylineShadowVerts(verts[:0], inds[:0], &geo, pts, hw, 4, -5, 1.2, col, 0.6)
	}); allocs != 0 {
		t.Fatalf("AppendPolylineShadowVerts allocated %.2f allocs/run", allocs)
	}

	makeScene := func(extra int) (*teishoku.World, *ShadowRenderSystem, *ebiten.Image, *BatchRenderer) {
		w := teishoku.NewWorld(128)
		tm := NewTextureManager()
		teishoku.AddResource(w.Resources(), tm)
		cam := ActiveCamera{
			HasCamera:  true,
			Zoom:       1.0,
			ViewBounds: NewRectangle(-100, -100, 500, 400),
		}
		teishoku.AddResource(w.Resources(), &cam)
		teishoku.NewBuilder[ShadowLightComponent](w).NewEntityWith(
			NewShadowLightComponent(0.55, -0.68, 0.45, WithShadowLightSoftness(0.5)),
		)
		b := teishoku.NewBuilder2[TransformComponent, ShadowComponent](w)
		for i := range 1 + extra {
			pos := Point{X: float64(40 + (i%10)*24), Y: float64(60 + (i/10)*24)}
			b.NewEntityWith(TransformComponent{Position: pos, Scale: Point{X: 1, Y: 1}}, NewContactCapsuleShadow(12, 5, 0.35))
		}
		shadowSys := NewShadowRenderSystem(
			WithShadowComposited(true),
			WithShadowBlur(2.0),
			WithShadowGlobalOpacity(0.45),
			WithShadowContactMinOpacity(0.25),
		)
		shadowSys.Initialize(w)

		aoVerts := make([]ebiten.Vertex, 0, 128)
		aoInds := make([]uint16, 0, 192)
		shadowSys.AddContactAODrawer(func(_ *teishoku.World, batch *BatchRenderer, _ *TextureManager, _ *ActiveCamera, _ ShadowLightComponent, _ bool) {
			aoVerts, aoInds = AppendPolylineShadowVerts(aoVerts[:0], aoInds[:0], nil, pts, hw, 0, 0, 1.0, col, 0.5)
			batch.AddCustomMeshesWithBlend(aoVerts, aoInds, ContactShadowTexture(), ShadowMaskBlend())
		})

		screen := ebiten.NewImage(320, 240)
		rdr := NewBatchRenderer()
		for range 3 {
			rdr.Begin(screen)
			shadowSys.Draw(w, rdr)
		}
		return w, shadowSys, screen, rdr
	}

	w1, sys1, scr1, rdr1 := makeScene(0)
	defer sys1.Dispose()
	defer scr1.Deallocate()
	allocsSmall := testing.AllocsPerRun(50, func() {
		rdr1.Begin(scr1)
		sys1.Draw(w1, rdr1)
	})

	w2, sys2, scr2, rdr2 := makeScene(24)
	defer sys2.Dispose()
	defer scr2.Deallocate()
	allocsLarge := testing.AllocsPerRun(50, func() {
		rdr2.Begin(scr2)
		sys2.Draw(w2, rdr2)
	})

	if allocsLarge != allocsSmall {
		t.Fatalf("expected 0 extra allocs/draw scaling from 1 to 25 capsule casters: small=%.2f large=%.2f", allocsSmall, allocsLarge)
	}
}

func TestProjectedShadowFadeExponentConcaveAndZeroAllocs(t *testing.T) {
	sh := NewProjectedShadow(0.55, -0.68, WithShadowFadeExponent(2.4))
	if !approxEqual(sh.FadeExponent, 2.4, 1e-9) {
		t.Fatalf("expected FadeExponent=2.4, got %.4f", sh.FadeExponent)
	}
	if def := NewProjectedShadow(0.55, -0.68, WithShadowFadeExponent(1.0)); def.FadeExponent != 0 {
		t.Fatalf("expected FadeExponent<=1.0 reset to 0, got %.4f", def.FadeExponent)
	}
	if neg := NewProjectedShadow(0.55, -0.68, WithShadowFadeExponent(-3.0)); neg.FadeExponent != 0 {
		t.Fatalf("expected negative FadeExponent reset to 0, got %.4f", neg.FadeExponent)
	}

	col := color.RGBA{R: 0, G: 0, B: 0, A: 255}
	tr := TransformComponent{Position: Point{X: 100, Y: 120}, Scale: Point{X: 1, Y: 1}, Offset: Point{X: 16, Y: 48}}
	sp := SpriteComponent{Width: 32, Height: 48}
	var quad [4]ebiten.Vertex
	var fade [6]ebiten.Vertex
	var split [8]ebiten.Vertex
	var splitFade [12]ebiten.Vertex

	// Standard projected quad.
	buildProjectedShadowVerticesOffset(&quad, &tr, &sp, &sh, Vector{}, 0.55, -0.68, 0, 0, 32, 48, col, 1.0, true)
	mr, mg, mb, ma := projectedFadeMidRGBA(col, 1.0, sh.FadeAlpha, sh.FadeExponent, true, false)
	expandProjectedQuadFadeBands(&fade, &quad, mr, mg, mb, ma)
	wantMid := float32(math.Pow(0.55, 2.4))
	if !approxEqual32(fade[0].ColorA, 1.0, 1e-5) || !approxEqual32(fade[4].ColorA, 0.0, 1e-5) {
		t.Fatalf("unexpected standard base/tip alpha: base=%.4f tip=%.4f", fade[0].ColorA, fade[4].ColorA)
	}
	if !approxEqual32(fade[2].ColorA, wantMid, 1e-5) || fade[2].ColorA >= 0.35*fade[0].ColorA {
		t.Fatalf("expected concave standard midAlpha %.4f < 0.35*base, got %.4f", wantMid, fade[2].ColorA)
	}
	if !approxEqual32(fade[2].DstY, quad[0].DstY+(quad[3].DstY-quad[0].DstY)*0.45, 1e-4) ||
		!approxEqual32(fade[2].SrcY, quad[0].SrcY+(quad[3].SrcY-quad[0].SrcY)*0.45, 1e-4) {
		t.Fatalf("expected mid row interpolated at 45%% DstY/SrcY, got DstY=%.3f SrcY=%.3f", fade[2].DstY, fade[2].SrcY)
	}

	// Split-bottom-trim projected mesh.
	shSplit := NewProjectedShadow(0.55, -0.68, WithShadowBottomTrim(8), WithShadowSplitBottomTrim(4, 0.35, 0.65), WithShadowFadeExponent(2.4))
	buildSplitProjectedShadowVerticesOffset(&split, &tr, &sp, &shSplit, Vector{}, 0.55, -0.68, 0, 0, 32, 48, col, 1.0, true, false)
	mr, mg, mb, ma = projectedFadeMidRGBA(col, 1.0, shSplit.FadeAlpha, shSplit.FadeExponent, true, false)
	expandSplitProjectedFadeBands(&splitFade, &split, mr, mg, mb, ma)
	for c := range 4 {
		if !approxEqual32(splitFade[c].ColorA, 1.0, 1e-5) || !approxEqual32(splitFade[8+c].ColorA, 0.0, 1e-5) {
			t.Fatalf("col %d unexpected split base/tip alpha: base=%.4f tip=%.4f", c, splitFade[c].ColorA, splitFade[8+c].ColorA)
		}
		if !approxEqual32(splitFade[4+c].ColorA, wantMid, 1e-5) || splitFade[4+c].ColorA >= 0.35*splitFade[c].ColorA {
			t.Fatalf("col %d expected concave split midAlpha %.4f < 0.35*base, got %.4f", c, wantMid, splitFade[4+c].ColorA)
		}
		wantY := split[c].DstY + (split[4+c].DstY-split[c].DstY)*0.45
		wantSrcY := split[c].SrcY + (split[4+c].SrcY-split[c].SrcY)*0.45
		if !approxEqual32(splitFade[4+c].DstY, wantY, 1e-4) || !approxEqual32(splitFade[4+c].SrcY, wantSrcY, 1e-4) {
			t.Fatalf("col %d mid row mismatch: DstY=%.3f/%.3f SrcY=%.3f/%.3f", c, splitFade[4+c].DstY, wantY, splitFade[4+c].SrcY, wantSrcY)
		}
	}

	if allocs := testing.AllocsPerRun(200, func() {
		r, g, b, a := projectedFadeMidRGBA(col, 1.0, sh.FadeAlpha, sh.FadeExponent, true, false)
		expandProjectedQuadFadeBands(&fade, &quad, r, g, b, a)
		expandSplitProjectedFadeBands(&splitFade, &split, r, g, b, a)
	}); allocs != 0 {
		t.Fatalf("expected 0.00 allocs/run for fade band expansion, got %.2f", allocs)
	}
}
