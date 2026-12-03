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
