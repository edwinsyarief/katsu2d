package katsu2d

import (
	"image/color"
	"math"
	"testing"

	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

func spawnTestGrassBlade(w *teishoku.World, ctrl *GrassControllerComponent, x, y float64, swaySeed float64) teishoku.Entity {
	builder := teishoku.NewBuilder3[TransformComponent, SpriteComponent, GrassComponent](w)
	ent := builder.NewEntityWith(
		TransformComponent{
			Position: Point{X: x, Y: y},
			Scale:    Point{X: 1, Y: 1},
			Offset:   Point{X: 8, Y: 20},
		},
		SpriteComponent{
			TextureID: 0,
			Width:     16,
			Height:    20,
			Bound:     Bound{Max: Point{X: 16, Y: 20}},
			Color:     color.RGBA{R: 255, G: 255, B: 255, A: 255},
			Opacity:   1.0,
		},
		GrassComponent{
			SwaySeed: swaySeed,
		},
	)
	if ctrl != nil {
		ctrl.RegisterBlade(ent, V(x, y))
	}
	return ent
}

func grassColorLum(c color.RGBA) float64 {
	return 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
}

func TestGrassLightReactionRespondsToSpotAndPointLights(t *testing.T) {
	w := teishoku.NewWorld(64)

	ctrl := NewGrassControllerComponent(
		w, nil, 1200, 800, 0, 0,
		WithEmptyGrassArea(),
		WithGrassWindForce(0.25),
		WithGrassWindSpeed(0.5),
		WithGrassLightReaction(0.75),
		WithGrassLightTranslucency(0.85),
	)
	teishoku.NewBuilder[GrassControllerComponent](w).NewEntityWith(*ctrl)

	// Place three grass blades:
	// 1. Inside the flashlight cone directly ahead of (200, 200) pointing +X (Direction = 0).
	// 2. Outside the flashlight cone behind/above at (200, 80) — also far from the campfire.
	// 3. Right beside a warm orange campfire at (700, 400).
	bladeInSpot := spawnTestGrassBlade(w, ctrl, 290, 200, 0.4)
	bladeUnlit := spawnTestGrassBlade(w, ctrl, 200, 80, 0.4)
	bladeNearFire := spawnTestGrassBlade(w, ctrl, 735, 405, 0.4)

	lightBuilder := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)

	// Player flashlight at (200, 200) aimed +X (0 rad), radius 240, cone 60 deg.
	spotEnt := lightBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 200}, Scale: Point{X: 1, Y: 1}},
		NewSpotLight2D(
			240, math.Pi/3.0,
			color.RGBA{R: 255, G: 240, B: 195, A: 255},
			WithLightDirection(0),
			WithLightIntensity(1.4),
			WithLightSoftEdge(0.35),
		),
	)

	// Warm campfire at (700, 400), radius 180.
	lightBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 700, Y: 400}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(
			180,
			color.RGBA{R: 255, G: 165, B: 65, A: 255},
			WithLightIntensity(1.5),
		),
	)

	grassSys := NewGrassControllerSystem()
	grassSys.Initialize(w)
	grassSys.Update(w, 1.0/60.0)

	spSpot := teishoku.GetComponent[SpriteComponent](w, bladeInSpot)
	spUnlit := teishoku.GetComponent[SpriteComponent](w, bladeUnlit)
	spFire := teishoku.GetComponent[SpriteComponent](w, bladeNearFire)

	lumSpot := grassColorLum(spSpot.Color)
	lumUnlit := grassColorLum(spUnlit.Color)
	lumFire := grassColorLum(spFire.Color)

	if lumSpot <= lumUnlit+10.0 {
		t.Fatalf("expected blade inside spotlight cone to be measurably brighter than unlit blade: spot=%+v (lum=%.1f), unlit=%+v (lum=%.1f)",
			spSpot.Color, lumSpot, spUnlit.Color, lumUnlit)
	}
	if lumFire <= lumUnlit+10.0 {
		t.Fatalf("expected blade near campfire to be measurably brighter than unlit blade: fire=%+v (lum=%.1f), unlit=%+v (lum=%.1f)",
			spFire.Color, lumFire, spUnlit.Color, lumUnlit)
	}
	if int(spFire.Color.R)-int(spFire.Color.B) <= int(spUnlit.Color.R)-int(spUnlit.Color.B)+8 {
		t.Fatalf("expected blade near warm campfire to have warmer R-B tint than unlit blade: fire=%+v, unlit=%+v",
			spFire.Color, spUnlit.Color)
	}

	// Turning the flashlight OFF must cleanly restore the blade inside the former cone
	// back to normal unlit grass tint.
	spotComp := teishoku.GetComponent[Light2DComponent](w, spotEnt)
	spotComp.Enabled = false
	grassSys.Update(w, 1.0/60.0)

	spSpotOff := teishoku.GetComponent[SpriteComponent](w, bladeInSpot)
	spUnlitAfter := teishoku.GetComponent[SpriteComponent](w, bladeUnlit)
	lumSpotOff := grassColorLum(spSpotOff.Color)
	lumUnlitAfter := grassColorLum(spUnlitAfter.Color)

	if lumSpotOff >= lumSpot-8.0 {
		t.Fatalf("expected turning flashlight OFF to drop blade brightness back to normal: on=%.1f, off=%.1f (%+v)",
			lumSpot, lumSpotOff, spSpotOff.Color)
	}
	if math.Abs(lumSpotOff-lumUnlitAfter) > 12.0 {
		t.Fatalf("expected blade with flashlight OFF to match normal unlit grass tint: spotOff=%+v (lum=%.1f), unlit=%+v (lum=%.1f)",
			spSpotOff.Color, lumSpotOff, spUnlitAfter.Color, lumUnlitAfter)
	}

	// Verify sunset golden-hour vs midnight ambient reaction via generic AmbientLight.
	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.DaylightFactor = 0.65
	amb.Color = color.RGBA{R: 255, G: 162, B: 112, A: 255}
	amb.ShadowOpacity = 0.25
	grassSys.Update(w, 1.0/60.0)
	sunsetCol := teishoku.GetComponent[SpriteComponent](w, bladeUnlit).Color

	amb.DaylightFactor = 0.0
	amb.Color = color.RGBA{R: 34, G: 50, B: 92, A: 255}
	amb.ShadowOpacity = 0.14
	grassSys.Update(w, 1.0/60.0)
	nightCol := teishoku.GetComponent[SpriteComponent](w, bladeUnlit).Color

	if int(sunsetCol.R)-int(sunsetCol.B) <= int(nightCol.R)-int(nightCol.B) {
		t.Fatalf("expected sunset grass to be warmer than moonlit night grass: sunset=%+v, night=%+v", sunsetCol, nightCol)
	}
	if grassColorLum(nightCol) >= grassColorLum(sunsetCol) {
		t.Fatalf("expected night unlit grass to be darker than sunset grass for contrast headroom: sunset=%+v, night=%+v", sunsetCol, nightCol)
	}
}

func TestGrassShadowDrawEmitsSingleBatchAndRespectsLOD(t *testing.T) {
	w := teishoku.NewWorld(256)

	ctrlInit := NewGrassControllerComponent(
		w, nil, 800, 600, 0, 0,
		WithEmptyGrassArea(),
		WithGrassShadowScale(1.2, 0.45),
	)
	if ctrlInit.ShadowEnabled {
		t.Fatalf("expected ShadowEnabled to default to false for backward compatibility")
	}
	ctrlEnt := teishoku.NewBuilder[GrassControllerComponent](w).NewEntityWith(*ctrlInit)
	ctrl := teishoku.GetComponent[GrassControllerComponent](w, ctrlEnt)

	// Spawn 40 on-screen blades inside [100..500, 100..400] and 10 off-screen blades at X=1500.
	const onScreenCount = 40
	for i := 0; i < onScreenCount; i++ {
		x := 120.0 + float64(i%8)*40.0
		y := 120.0 + float64(i/8)*50.0
		spawnTestGrassBlade(w, ctrl, x, y, float64(i)*0.3)
	}
	for i := 0; i < 10; i++ {
		spawnTestGrassBlade(w, ctrl, 1500.0+float64(i)*12.0, 200.0, float64(i)*0.2)
	}

	grassSys := NewGrassControllerSystem()
	grassSys.Initialize(w)

	// Configure active camera covering [0..800, 0..600] at Zoom=1.0 (LOD stride 1).
	cam, _ := teishoku.GetResource[ActiveCamera](w.Resources())
	cam.HasCamera = true
	cam.Zoom = 1.0
	cam.Position = V(400, 300)
	cam.ViewBounds = Rectangle{Min: V(0, 0), Max: V(800, 600)}

	screen := ebiten.NewImage(320, 240)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()

	// 1. ShadowEnabled == false: Draw must cleanly skip and emit 0 vertices.
	rdr.Begin(screen)
	grassSys.Update(w, 1.0/60.0)
	grassSys.Draw(w, rdr)
	if len(rdr.vertices) != 0 || len(rdr.indices) != 0 || rdr.currentImage != nil {
		t.Fatalf("expected 0 shadow geometry when ShadowEnabled=false, got verts=%d inds=%d img=%v",
			len(rdr.vertices), len(rdr.indices), rdr.currentImage)
	}

	// 2. Enable shadows via option helper behavior (ShadowEnabled=true, ShadowOpacity=0.38).
	WithGrassShadows(0.38)(ctrl)
	rdr.Begin(screen)
	grassSys.Update(w, 1.0/60.0)
	grassSys.Draw(w, rdr)

	if rdr.currentImage != contactShadowTexture() {
		t.Fatalf("expected all grass shadows to batch with contactShadowTexture(), got %v", rdr.currentImage)
	}
	if len(rdr.vertices) != onScreenCount*4 || len(rdr.indices) != onScreenCount*6 {
		t.Fatalf("expected single batch of %d on-screen shadow quads (%d verts, %d inds), got verts=%d inds=%d",
			onScreenCount, onScreenCount*4, onScreenCount*6, len(rdr.vertices), len(rdr.indices))
	}

	// Record midday alpha & position under generic AmbientLight resource.
	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.DaylightFactor = 1.0
	amb.ShadowOpacity = 0.40
	rdr.Begin(screen)
	grassSys.Update(w, 1.0/60.0)
	grassSys.Draw(w, rdr)
	dayAlpha := rdr.vertices[0].ColorA

	amb.DaylightFactor = 0.0
	amb.ShadowOpacity = 0.14
	rdr.Begin(screen)
	grassSys.Update(w, 1.0/60.0)
	grassSys.Draw(w, rdr)
	nightAlpha := rdr.vertices[0].ColorA

	if nightAlpha >= dayAlpha {
		t.Fatalf("expected night grass shadow opacity (%.4f) to be softer than daytime (%.4f)", nightAlpha, dayAlpha)
	}

	// 3. Zoomed-out camera (Zoom=0.40 -> grassLODStride == 4) must reduce emitted shadow quads!
	cam.Zoom = 0.40
	rdr.Begin(screen)
	grassSys.Update(w, 1.0/60.0)
	grassSys.Draw(w, rdr)

	lodQuads := len(rdr.vertices) / 4
	if lodQuads == 0 || lodQuads >= onScreenCount/2 {
		t.Fatalf("expected zoomed-out LOD stride 4 to significantly reduce shadow quads from %d, got %d",
			onScreenCount, lodQuads)
	}
}

func TestGrassPerBladeOccluderShadowDarkening(t *testing.T) {
	w := teishoku.NewWorld(64)

	ctrlInit := NewGrassControllerComponent(
		w, nil, 1200, 800, 0, 0,
		WithEmptyGrassArea(),
		WithGrassWindForce(0.10),
		WithGrassWindSpeed(0.5),
		WithGrassLightReaction(0.82),
		WithGrassLightTranslucency(0.85),
	)
	ctrlEnt := teishoku.NewBuilder[GrassControllerComponent](w).NewEntityWith(*ctrlInit)
	ctrl := teishoku.GetComponent[GrassControllerComponent](w, ctrlEnt)

	// Campfire point light at (300, 300), radius 240, casting shadows.
	lightBuilder := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	lightBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 300, Y: 300}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(
			240,
			color.RGBA{R: 255, G: 176, B: 84, A: 255},
			WithLightIntensity(1.35),
			WithLightCastShadows(true),
		),
	)

	// Circle occluder (e.g., player standing near the campfire) at (355, 300).
	occBuilder := teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w)
	occBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 355, Y: 300}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(
			14,
			WithOccluderOpacity(0.94),
			WithOccluderShadowLength(180),
		),
	)

	// Two grass blades at the exact same distance (95px) from the campfire with identical SwaySeed:
	// - bladeShadowed directly behind the occluder at (395, 300)
	// - bladeLit unoccluded above the campfire at (300, 205)
	// Plus an unlit reference blade outside the light radius at (800, 600).
	bladeShadowed := spawnTestGrassBlade(w, ctrl, 395, 300, 0.5)
	bladeLit := spawnTestGrassBlade(w, ctrl, 300, 205, 0.5)
	bladeUnlit := spawnTestGrassBlade(w, ctrl, 800, 600, 0.5)

	grassSys := NewGrassControllerSystem()
	grassSys.Initialize(w)
	grassSys.Update(w, 1.0/60.0)

	spShadowed := teishoku.GetComponent[SpriteComponent](w, bladeShadowed)
	spLit := teishoku.GetComponent[SpriteComponent](w, bladeLit)
	spUnlit := teishoku.GetComponent[SpriteComponent](w, bladeUnlit)

	lumShadowed := grassColorLum(spShadowed.Color)
	lumLit := grassColorLum(spLit.Color)
	lumUnlit := grassColorLum(spUnlit.Color)

	if lumShadowed >= lumLit-25.0 {
		t.Fatalf("expected occluded blade behind circle occluder to be measurably darker than unoccluded blade at same distance: shadowed=%+v (lum=%.1f), lit=%+v (lum=%.1f)",
			spShadowed.Color, lumShadowed, spLit.Color, lumLit)
	}
	if lumShadowed >= lumUnlit-10.0 {
		t.Fatalf("expected occluded blade in cast shadow to be darker than ambient unlit blade: shadowed=%+v (lum=%.1f), unlit=%+v (lum=%.1f)",
			spShadowed.Color, lumShadowed, spUnlit.Color, lumUnlit)
	}
	if spShadowed.Opacity != 1.0 {
		t.Fatalf("expected occluded grass blade to remain fully opaque (Opacity=1.0), got %.3f", spShadowed.Opacity)
	}
}

func BenchmarkGrassUpdateWithLights(b *testing.B) {
	w := teishoku.NewWorld(1024)

	ctrlInit := NewGrassControllerComponent(
		w, nil, 1280, 720, 0, 0,
		WithEmptyGrassArea(),
		WithGrassShadows(0.34),
		WithGrassLightReaction(0.65),
	)
	ctrlEnt := teishoku.NewBuilder[GrassControllerComponent](w).NewEntityWith(*ctrlInit)
	ctrl := teishoku.GetComponent[GrassControllerComponent](w, ctrlEnt)

	// Spawn 600 grass blades across the visible viewport.
	for i := 0; i < 600; i++ {
		x := 64.0 + float64(i%30)*38.0
		y := 64.0 + float64(i/30)*30.0
		spawnTestGrassBlade(w, ctrl, x, y, float64(i)*0.17)
	}

	// Spawn 4 active lights: 1 player flashlight spotlight + 3 campfires.
	lightBuilder := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	lightBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 420, Y: 320}, Scale: Point{X: 1, Y: 1}},
		NewSpotLight2D(320, math.Pi/3.0, color.RGBA{R: 255, G: 245, B: 215, A: 255},
			WithLightDirection(0.25),
			WithLightIntensity(1.4),
			WithLightDaylightVisible(0.7),
		),
	)
	campfireCoords := [3]Point{{X: 220, Y: 200}, {X: 760, Y: 280}, {X: 980, Y: 520}}
	for idx, pos := range campfireCoords {
		lightBuilder.NewEntityWith(
			TransformComponent{Position: pos, Scale: Point{X: 1, Y: 1}},
			NewPointLight2D(220, color.RGBA{R: 255, G: 170, B: 75, A: 255},
				WithLightIntensity(1.35),
				WithLightFlicker(0.12, 7.5, float64(idx)*1.3),
			),
		)
	}

	grassSys := NewGrassControllerSystem()
	grassSys.Initialize(w)

	cam, _ := teishoku.GetResource[ActiveCamera](w.Resources())
	cam.HasCamera = true
	cam.Zoom = 1.0
	cam.Position = V(640, 360)
	cam.ViewBounds = Rectangle{Min: V(0, 0), Max: V(1280, 720)}

	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.DaylightFactor = 0.55
	amb.Color = color.RGBA{R: 255, G: 162, B: 112, A: 255}
	amb.ShadowOpacity = 0.28

	const dt = 1.0 / 60.0
	// Warm up internal buffers before timing.
	grassSys.Update(w, dt)
	grassSys.Update(w, dt)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		grassSys.Update(w, dt)
	}
}

func BenchmarkGrassShadowDraw(b *testing.B) {
	w := teishoku.NewWorld(1024)

	ctrlInit := NewGrassControllerComponent(
		w, nil, 1280, 720, 0, 0,
		WithEmptyGrassArea(),
		WithGrassShadows(0.34),
		WithGrassLightReaction(0.65),
	)
	ctrlEnt := teishoku.NewBuilder[GrassControllerComponent](w).NewEntityWith(*ctrlInit)
	ctrl := teishoku.GetComponent[GrassControllerComponent](w, ctrlEnt)

	for i := 0; i < 600; i++ {
		x := 64.0 + float64(i%30)*38.0
		y := 64.0 + float64(i/30)*30.0
		spawnTestGrassBlade(w, ctrl, x, y, float64(i)*0.17)
	}

	lightBuilder := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	lightBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 420, Y: 320}, Scale: Point{X: 1, Y: 1}},
		NewSpotLight2D(320, math.Pi/3.0, color.RGBA{R: 255, G: 245, B: 215, A: 255},
			WithLightDirection(0.25),
			WithLightIntensity(1.4),
		),
	)

	grassSys := NewGrassControllerSystem()
	grassSys.Initialize(w)

	cam, _ := teishoku.GetResource[ActiveCamera](w.Resources())
	cam.HasCamera = true
	cam.Zoom = 1.0
	cam.Position = V(640, 360)
	cam.ViewBounds = Rectangle{Min: V(0, 0), Max: V(1280, 720)}

	screen := ebiten.NewImage(320, 240)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()

	// Warm up BatchRenderer & contactShadowTexture once before timing.
	grassSys.Update(w, 1.0/60.0)
	rdr.Begin(screen)
	grassSys.Draw(w, rdr)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rdr.Begin(screen)
		grassSys.Draw(w, rdr)
	}
}

func TestGrassForceSourceCullingAndTouchedReset(t *testing.T) {
	w := teishoku.NewWorld(256)
	ctrlInit := NewGrassControllerComponent(
		w, nil, 4096, 4096, 0, 0,
		WithEmptyGrassArea(),
		WithGrassForceBaseAcceleration(12000),
	)
	ctrlEnt := teishoku.NewBuilder[GrassControllerComponent](w).NewEntityWith(*ctrlInit)
	ctrl := teishoku.GetComponent[GrassControllerComponent](w, ctrlEnt)

	visibleBlade := spawnTestGrassBlade(w, ctrl, 220, 220, 0.5)
	offscreenBlade := spawnTestGrassBlade(w, ctrl, 3400, 3400, 0.5)

	grassSys := NewGrassControllerSystem()
	grassSys.Initialize(w)

	cam, _ := teishoku.GetResource[ActiveCamera](w.Resources())
	cam.HasCamera = true
	cam.Zoom = 1.0
	cam.Position = V(250, 250)
	cam.ViewBounds = Rectangle{Min: V(0, 0), Max: V(500, 500)}

	ctrl.ExternalForceSources = []ForceSource{
		{Position: V(215, 220), Radius: 36, Strength: 5.0},
		{Position: V(3395, 3400), Radius: 36, Strength: 5.0},
	}
	grassSys.Update(w, 1.0/60.0)

	gVis := teishoku.GetComponent[GrassComponent](w, visibleBlade)
	gOff := teishoku.GetComponent[GrassComponent](w, offscreenBlade)
	if gVis.AccumulatedForce == 0 {
		t.Fatal("expected visible blade inside force source to receive non-zero AccumulatedForce")
	}
	if gOff.AccumulatedForce != 0 {
		t.Fatalf("expected off-screen force source to be camera-culled, got AccumulatedForce=%v", gOff.AccumulatedForce)
	}

	// Clearing force sources must reset previously touched blade's AccumulatedForce back to 0 on next frame.
	ctrl.ExternalForceSources = ctrl.ExternalForceSources[:0]
	grassSys.Update(w, 1.0/60.0)
	if gVis.AccumulatedForce != 0 {
		t.Fatalf("expected touched blade AccumulatedForce to reset to 0 after sources removed, got %v", gVis.AccumulatedForce)
	}
}

func BenchmarkGrassControllerCrowdedCreatures(b *testing.B) {
	w := teishoku.NewWorld(8192)
	ctrlInit := NewGrassControllerComponent(
		w, nil, 7168, 7168, 0, 0,
		WithEmptyGrassArea(),
		WithGrassForceBaseAcceleration(12000),
		WithGrassLightReaction(0.8),
		WithGrassLightTranslucency(0.85),
	)
	ctrlEnt := teishoku.NewBuilder[GrassControllerComponent](w).NewEntityWith(*ctrlInit)
	ctrl := teishoku.GetComponent[GrassControllerComponent](w, ctrlEnt)

	// 4,000 grass blades spread across the map with ~1,000 dense blades inside the active camera viewport.
	for i := 0; i < 1000; i++ {
		x := 1100.0 + float64(i%40)*20.0
		y := 1080.0 + float64(i/40)*20.0
		spawnTestGrassBlade(w, ctrl, x, y, float64(i)*0.19)
	}
	for i := 0; i < 3000; i++ {
		x := 3000.0 + float64(i%60)*60.0
		y := 3000.0 + float64(i/60)*60.0
		spawnTestGrassBlade(w, ctrl, x, y, float64(i)*0.23)
	}

	// Simulate 68 creature ForceSources (8 overlapping right inside the dense grass field + 60 off-screen).
	sources := make([]ForceSource, 0, 68)
	for i := 0; i < 8; i++ {
		sources = append(sources, ForceSource{
			Position: V(1380+float64(i%4)*32, 1260+float64(i/4)*28),
			Radius:   34,
			Strength: 4.8,
		})
	}
	for i := 0; i < 60; i++ {
		sources = append(sources, ForceSource{
			Position: V(3200+float64(i%10)*320, 3200+float64(i/10)*320),
			Radius:   30,
			Strength: 4.0,
		})
	}
	ctrl.ExternalForceSources = sources

	grassSys := NewGrassControllerSystem()
	grassSys.Initialize(w)

	cam, _ := teishoku.GetResource[ActiveCamera](w.Resources())
	cam.HasCamera = true
	cam.Zoom = 1.0
	cam.Position = V(1480, 1300)
	cam.ViewBounds = Rectangle{Min: V(1000, 1000), Max: V(1960, 1600)}

	// Warm up internal scratch slices.
	grassSys.Update(w, 1.0/60.0)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		grassSys.Update(w, 1.0/60.0)
	}
}

func TestGrassPerBladeOccluderChainAndBoxShadowDarkening(t *testing.T) {
	w := teishoku.NewWorld(64)

	ctrlInit := NewGrassControllerComponent(
		w, nil, 1200, 800, 0, 0,
		WithEmptyGrassArea(),
		WithGrassWindForce(0.10),
		WithGrassWindSpeed(0.5),
		WithGrassLightReaction(0.82),
		WithGrassLightTranslucency(0.85),
	)
	ctrlEnt := teishoku.NewBuilder[GrassControllerComponent](w).NewEntityWith(*ctrlInit)
	ctrl := teishoku.GetComponent[GrassControllerComponent](w, ctrlEnt)

	// Point light at (300, 300), radius 240, casting shadows.
	lightBuilder := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	lightBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 300, Y: 300}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(
			240,
			color.RGBA{R: 255, G: 176, B: 84, A: 255},
			WithLightIntensity(1.35),
			WithLightCastShadows(true),
		),
	)

	// 2-point OccluderChain spanning vertically from (355, 260) to (355, 340) so midpoint (355, 300) blocks light -> bladeChainShadowed.
	occBuilder := teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w)
	occBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 355, Y: 300}, Scale: Point{X: 1, Y: 1}},
		NewChainOccluder(
			[]Vector{V(355, 260), V(355, 340)},
			14,
			WithOccluderOpacity(0.94),
			WithOccluderShadowLength(180),
		),
	)

	// Box/Polygon occluder centered at (245, 300) blocking light -> bladeBoxShadowed at (205, 300).
	occBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 245, Y: 300}, Scale: Point{X: 1, Y: 1}},
		NewBoxOccluder(
			28, 28,
			WithOccluderOpacity(0.94),
			WithOccluderShadowLength(180),
		),
	)

	bladeChainShadowed := spawnTestGrassBlade(w, ctrl, 395, 300, 0.5)
	bladeBoxShadowed := spawnTestGrassBlade(w, ctrl, 205, 300, 0.5)
	bladeLit := spawnTestGrassBlade(w, ctrl, 300, 205, 0.5)
	bladeUnlit := spawnTestGrassBlade(w, ctrl, 800, 600, 0.5)

	grassSys := NewGrassControllerSystem()
	grassSys.Initialize(w)
	grassSys.Update(w, 1.0/60.0)

	spChain := teishoku.GetComponent[SpriteComponent](w, bladeChainShadowed)
	spBox := teishoku.GetComponent[SpriteComponent](w, bladeBoxShadowed)
	spLit := teishoku.GetComponent[SpriteComponent](w, bladeLit)
	spUnlit := teishoku.GetComponent[SpriteComponent](w, bladeUnlit)

	lumChain := grassColorLum(spChain.Color)
	lumBox := grassColorLum(spBox.Color)
	lumLit := grassColorLum(spLit.Color)
	lumUnlit := grassColorLum(spUnlit.Color)

	if lumChain >= lumLit-25.0 || lumChain >= lumUnlit-10.0 {
		t.Fatalf("expected blade behind OccluderChain midpoint to darken cleanly: chain=%+v (lum=%.1f), lit=%+v (lum=%.1f), unlit=%+v (lum=%.1f)",
			spChain.Color, lumChain, spLit.Color, lumLit, spUnlit.Color, lumUnlit)
	}
	if lumBox >= lumLit-25.0 || lumBox >= lumUnlit-10.0 {
		t.Fatalf("expected blade behind Box/Polygon occluder to darken cleanly: box=%+v (lum=%.1f), lit=%+v (lum=%.1f), unlit=%+v (lum=%.1f)",
			spBox.Color, lumBox, spLit.Color, lumLit, spUnlit.Color, lumUnlit)
	}
	if spChain.Opacity != 1.0 || spBox.Opacity != 1.0 {
		t.Fatalf("expected occluded blades to remain opaque, got chain=%.3f box=%.3f", spChain.Opacity, spBox.Opacity)
	}
}

func TestGrassProjectedSilhouetteShadowsSingleBatchAndZeroAllocs(t *testing.T) {
	w := teishoku.NewWorld(64)

	tm := NewTextureManager(WithAtlasSize(128, 128))
	tuftImg := ebiten.NewImage(16, 24)
	defer tuftImg.Deallocate()
	tuftImg.Fill(color.RGBA{R: 120, G: 200, B: 90, A: 255})
	texID := tm.Add(tuftImg)
	atlasImg := tm.Get(texID)
	if atlasImg == nil {
		t.Fatal("expected valid atlas texture for test grass tuft")
	}

	ctrlInit := NewGrassControllerComponent(
		w, tm, 800, 600, 0, 0,
		WithEmptyGrassArea(),
		WithGrassShadows(0.38),
	)
	ctrlEnt := teishoku.NewBuilder[GrassControllerComponent](w).NewEntityWith(*ctrlInit)
	ctrl := teishoku.GetComponent[GrassControllerComponent](w, ctrlEnt)

	bladeBuilder := teishoku.NewBuilder3[TransformComponent, SpriteComponent, GrassComponent](w)
	const count = 8
	for i := 0; i < count; i++ {
		x := 200.0 + float64(i)*24.0
		y := 220.0
		ent := bladeBuilder.NewEntityWith(
			TransformComponent{
				Position: Point{X: x, Y: y},
				Scale:    Point{X: 1, Y: 1},
				Offset:   Point{X: 8, Y: 24},
			},
			SpriteComponent{
				TextureID: texID,
				Width:     16,
				Height:    24,
				Bound:     Bound{Max: Point{X: 16, Y: 24}},
				Color:     color.RGBA{R: 255, G: 255, B: 255, A: 255},
				Opacity:   1.0,
			},
			GrassComponent{SwaySeed: float64(i) * 0.3},
		)
		ctrl.RegisterBlade(ent, V(x, y))
	}

	grassSys := NewGrassControllerSystem()
	grassSys.Initialize(w)

	cam, _ := teishoku.GetResource[ActiveCamera](w.Resources())
	cam.HasCamera = true
	cam.Zoom = 1.0
	cam.Position = V(400, 300)
	cam.ViewBounds = Rectangle{Min: V(0, 0), Max: V(800, 600)}

	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.DaylightFactor = 1.0
	amb.ShadowOpacity = 0.40

	screen := ebiten.NewImage(320, 240)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()

	// Warm up before assertions & alloc checks.
	grassSys.Update(w, 1.0/60.0)
	rdr.Begin(screen)
	grassSys.Draw(w, rdr)

	if rdr.currentImage != atlasImg {
		t.Fatalf("expected projected grass silhouette shadows to batch on tuft atlas image, got %v", rdr.currentImage)
	}
	if len(rdr.vertices) != count*4 || len(rdr.indices) != count*6 {
		t.Fatalf("expected %d projected shadow quads (%d verts, %d inds), got verts=%d inds=%d",
			count, count*4, count*6, len(rdr.vertices), len(rdr.indices))
	}
	// Tip vertex must project noticeably away from root vertex along ground plane.
	rootY := rdr.vertices[0].DstY
	tipY := rdr.vertices[3].DstY
	if math.Abs(float64(tipY-rootY)) < 6.0 {
		t.Fatalf("expected projected daytime grass silhouette length >= 6px, got rootY=%.2f tipY=%.2f", rootY, tipY)
	}

	// Nighttime bright point light directly above blades at (200, 140) should cast strong +Y silhouette away from light.
	amb.DaylightFactor = 0.0
	teishoku.NewBuilder2[TransformComponent, Light2DComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 140}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(260, color.RGBA{R: 255, G: 200, B: 120, A: 255}, WithLightIntensity(1.4)),
	)
	grassSys.Update(w, 1.0/60.0)
	rdr.Begin(screen)
	grassSys.Draw(w, rdr)
	litAlpha := rdr.vertices[0].ColorA
	if litAlpha < 0.40 {
		t.Fatalf("expected crisp boosted shadow contrast under bright beam (>= 0.40), got %.3f", litAlpha)
	}
	if rdr.vertices[3].DstY <= rdr.vertices[0].DstY+6.0 {
		t.Fatalf("expected night light above blade to project shadow downward (+Y), got rootY=%.2f tipY=%.2f",
			rdr.vertices[0].DstY, rdr.vertices[3].DstY)
	}

	// Verify Draw allocates zero heap bytes per call once warmed up.
	allocs := testing.AllocsPerRun(20, func() {
		rdr.Begin(screen)
		grassSys.Draw(w, rdr)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocations in GrassControllerSystem.Draw, got %.1f", allocs)
	}
}

func TestSetLODEnabledFalsePreservesFullDetailAtLowZoom(t *testing.T) {
	w := teishoku.NewWorld(256)
	teishoku.AddResource(w.Resources(), NewTextureManager())

	ctrlInit := NewGrassControllerComponent(
		w, nil, 1600, 1200, 0, 0,
		WithEmptyGrassArea(),
		WithGrassShadows(0.38),
		WithGrassOrderable(true),
	)
	ctrlEnt := teishoku.NewBuilder[GrassControllerComponent](w).NewEntityWith(*ctrlInit)
	ctrl := teishoku.GetComponent[GrassControllerComponent](w, ctrlEnt)

	const bladeCount = 16
	orderBldr := teishoku.NewBuilder[OrderableComponent](w)
	for i := 0; i < bladeCount; i++ {
		x := 200.0 + float64(i%4)*28.0
		y := 200.0 + float64(i/4)*28.0
		ent := spawnTestGrassBlade(w, ctrl, x, y, float64(i)*0.25)
		orderBldr.Set(ent, NewYOrderableComponent(0))
	}

	// Add a small contact shadow that would normally be culled below Zoom=0.60 (maxR*2*0.45 = 2.7 < 4.0).
	teishoku.NewBuilder2[TransformComponent, ShadowComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 250, Y: 250}, Scale: Point{X: 1, Y: 1}},
		NewContactShadow(3.0, 2.0),
	)

	grassSys := NewGrassControllerSystem()
	grassSys.Initialize(w)
	grassSys.SetLODEnabled(false)

	orderSys := NewOrderedSpriteSystem()
	orderSys.Initialize(w)
	orderSys.SetLODEnabled(false)

	shadowSys := NewShadowRenderSystem(
		WithShadowComposited(true),
		WithShadowBlur(2.0),
	)
	shadowSys.Initialize(w)
	shadowSys.SetLODEnabled(false)

	cam, _ := teishoku.GetResource[ActiveCamera](w.Resources())
	cam.HasCamera = true
	cam.Zoom = 0.45
	cam.Position = V(250, 250)
	cam.ViewBounds = Rectangle{Min: V(0, 0), Max: V(800, 600)}

	screen := ebiten.NewImage(320, 240)
	defer screen.Deallocate()
	defer shadowSys.Dispose()
	rdr := NewBatchRenderer()

	grassSys.Update(w, 1.0/60.0)
	orderSys.Update(w, 1.0/60.0)

	if len(orderSys.entries) != bladeCount {
		t.Fatalf("expected all %d ordered grass sprites kept at Zoom=0.45 with LOD disabled, got %d",
			bladeCount, len(orderSys.entries))
	}

	rdr.Begin(screen)
	grassSys.Draw(w, rdr)
	if len(rdr.vertices) != bladeCount*4 {
		t.Fatalf("expected all %d grass shadow quads drawn at Zoom=0.45 with LOD disabled, got %d",
			bladeCount, len(rdr.vertices)/4)
	}

	rdr.Begin(screen)
	shadowSys.Draw(w, rdr)
	if shadowSys.blurTarget == nil {
		t.Fatal("expected composited shadow blur target to remain active at Zoom=0.45 with LOD disabled")
	}
}

func TestShadowMaskBlendAddMaskDrawerAndBottomTrim(t *testing.T) {
	// 1. ShadowMaskBlend must use BlendOperationMax on RGB & Alpha so overlapping shadows never double-darken.
	b := ShadowMaskBlend()
	if b.BlendOperationRGB != ebiten.BlendOperationMax || b.BlendOperationAlpha != ebiten.BlendOperationMax ||
		b.BlendFactorSourceRGB != ebiten.BlendFactorOne || b.BlendFactorDestinationRGB != ebiten.BlendFactorOne ||
		b.BlendFactorSourceAlpha != ebiten.BlendFactorOne || b.BlendFactorDestinationAlpha != ebiten.BlendFactorOne {
		t.Fatalf("unexpected ShadowMaskBlend configuration: %+v", b)
	}

	// 2. AddMaskDrawer must execute inside composited mask + blur pass even with zero ShadowComponent entities.
	w := teishoku.NewWorld(32)
	tm := NewTextureManager()
	teishoku.AddResource(w.Resources(), tm)

	shadowSys := NewShadowRenderSystem(
		WithShadowComposited(true),
		WithShadowBlur(2.0),
	)
	shadowSys.Initialize(w)
	defer shadowSys.Dispose()

	called := 0
	var gotLight ShadowLightComponent
	var gotHasLight bool
	teishoku.NewBuilder[ShadowLightComponent](w).NewEntityWith(NewShadowLightComponent(0.55, -0.68, 0.42))

	shadowSys.AddMaskDrawer(func(
		_ *teishoku.World,
		batch *BatchRenderer,
		gotTM *TextureManager,
		_ *ActiveCamera,
		light ShadowLightComponent,
		hasLight bool,
	) {
		called++
		gotLight = light
		gotHasLight = hasLight
		if batch == nil || gotTM == nil {
			t.Fatal("expected non-nil shadow batch and TextureManager inside ShadowMaskDrawer")
		}
		tex := gotTM.Get(0)
		verts := [4]ebiten.Vertex{
			{DstX: 40, DstY: 80, SrcX: 0, SrcY: 0, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1},
			{DstX: 60, DstY: 80, SrcX: 1, SrcY: 0, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1},
			{DstX: 70, DstY: 50, SrcX: 1, SrcY: 1, ColorR: 0.2, ColorG: 0.2, ColorB: 0.2, ColorA: 0.2},
			{DstX: 50, DstY: 50, SrcX: 0, SrcY: 1, ColorR: 0.2, ColorG: 0.2, ColorB: 0.2, ColorA: 0.2},
		}
		inds := [6]uint16{0, 1, 2, 0, 2, 3}
		batch.AddCustomMeshesWithBlend(verts[:], inds[:], tex, ShadowMaskBlend())
	})

	screen := ebiten.NewImage(160, 120)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()
	rdr.Begin(screen)
	shadowSys.Draw(w, rdr)

	if called != 1 || !gotHasLight || math.Abs(gotLight.Angle-0.55) > 1e-6 {
		t.Fatalf("expected AddMaskDrawer callback once with active ShadowLightComponent, called=%d hasLight=%v light=%+v",
			called, gotHasLight, gotLight)
	}
	if shadowSys.blurTarget == nil {
		t.Fatal("expected AddMaskDrawer pass to trigger composited shadowTarget + blurTarget")
	}

	shadowSys.ClearMaskDrawers()
	rdr.Begin(screen)
	shadowSys.Draw(w, rdr)
	if called != 1 {
		t.Fatalf("expected ClearMaskDrawers to remove drawer, got called=%d", called)
	}

	// 3. BottomTrim trims transparent bottom padding and anchors base tightly at visible boots/feet.
	tr := &TransformComponent{
		Position: Point{X: 100, Y: 200},
		Offset:   Point{X: 28, Y: 48},
		Scale:    Point{X: 1, Y: 1},
	}
	sp := &SpriteComponent{Width: 56, Height: 56}
	shTrim := NewProjectedShadow(0.55, -0.68, WithShadowBottomTrim(8))
	if shTrim.BottomTrim != 8 {
		t.Fatalf("expected BottomTrim=8 via WithShadowBottomTrim, got %v", shTrim.BottomTrim)
	}
	var dst [4]ebiten.Vertex
	buildProjectedShadowVertices(&dst, tr, sp, &shTrim, 0.55, -0.68, 0, 0, 56, 56, color.RGBA{A: 255}, 0.4, true)

	// With dstH=56, BottomTrim=8 -> effH=48, Offset.Y=48 -> base ly=0 -> dst[0].DstY == 200 (zero 8px gap!).
	if math.Abs(float64(dst[0].DstY)-200.0) > 1e-4 {
		t.Fatalf("expected trimmed shadow base DstY=200.0 (no transparent padding gap), got %.3f", dst[0].DstY)
	}
	// effSrcMaxY = 56 - 8*(56/56) = 48.0.
	if math.Abs(float64(dst[0].SrcY)-48.0) > 1e-4 {
		t.Fatalf("expected trimmed shadow base SrcY=48.0, got %.3f", dst[0].SrcY)
	}
	// projY = effH * length = 48 * (-0.68) = -32.64 -> dst[2].DstY == 200 - 32.64 = 167.36.
	if math.Abs(float64(dst[2].DstY)-(200.0-48.0*0.68)) > 1e-3 {
		t.Fatalf("expected trimmed shadow tip DstY=167.36, got %.3f", dst[2].DstY)
	}
}
