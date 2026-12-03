package katsu2d

import (
	"image/color"
	"math"
	"testing"

	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

func TestWindSystemAutoSyncToGrassFoliageAndCloth(t *testing.T) {
	w := teishoku.NewWorld(64)

	// 1. Unified WindControllerComponent.
	windEnt := teishoku.NewBuilder[WindControllerComponent](w).NewEntityWith(
		NewWindControllerComponent(
			WithWindDirection(0.6, 0.8),
			WithWindStrength(1.2),
			WithWindSpeed(1.5),
			WithWindTurbulence(0.4),
		),
	)
	wc := GetWindController(w)
	if wc == nil {
		t.Fatal("expected GetWindController to find WindControllerComponent")
	}

	wc.AddGust(StrongWindGust{
		StartPos:        V(0, 50),
		EndPos:          V(200, 50),
		Width:           100,
		Length:          100,
		Strength:        6.0,
		Duration:        0.5,
		FadeInDuration:  0.1,
		FadeOutDuration: 0.1,
	})
	wc.SetForceSources(ForceSource{Position: V(64, 64), Radius: 48, Strength: 5.0})

	// 2. Streamed GrassControllerComponent with WithEmptyGrassArea + RegisterBlade + PruneDead.
	grassInit := NewGrassControllerComponent(
		w, nil, 256, 256, 0, 0,
		WithEmptyGrassArea(),
		WithGrassDensity(10),
	)
	grassCtrlEnt := teishoku.NewBuilder[GrassControllerComponent](w).NewEntityWith(*grassInit)
	gc := teishoku.GetComponent[GrassControllerComponent](w, grassCtrlEnt)

	grassFilter := teishoku.NewFilter[GrassComponent](w)
	if grassFilter.Count() != 0 {
		t.Fatalf("expected 0 initial grass blades with WithEmptyGrassArea, got %d", grassFilter.Count())
	}

	bladeBuilder := teishoku.NewBuilder3[TransformComponent, SpriteComponent, GrassComponent](w)
	blade1 := bladeBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 60, Y: 60}, Scale: Point{X: 1, Y: 1}},
		NewSpriteComponent(0, 8, 16),
		GrassComponent{SwaySeed: 0.5},
	)
	blade2 := bladeBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 70, Y: 60}, Scale: Point{X: 1, Y: 1}},
		NewSpriteComponent(0, 8, 16),
		GrassComponent{SwaySeed: 1.2},
	)
	gc.RegisterBlade(blade1, V(60, 60))
	gc.RegisterBlade(blade2, V(70, 60))

	if got := len(gc.Quadtree.Query(gc.Quadtree.Bounds())); got != 2 {
		t.Fatalf("expected 2 registered blades in quadtree, got %d", got)
	}

	// 3. FoliageControllerComponent.
	folInit := NewFoliageControllerComponent()
	folCtrlEnt := teishoku.NewBuilder[FoliageControllerComponent](w).NewEntityWith(*folInit)
	fc := teishoku.GetComponent[FoliageControllerComponent](w, folCtrlEnt)

	// 4. ClothComponent + ClothSystem.
	clothEnt := teishoku.NewBuilder4[TransformComponent, SpriteComponent, MeshComponent, ClothComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 100, Y: 100}, Scale: Point{X: 1, Y: 1}},
		NewSpriteComponent(0, 32, 24),
		MeshComponent{MeshType: MeshTypeGrid, Cols: 4, Rows: 3, IsDirty: true},
		NewClothComponent(4, 3),
	)
	clothSys := NewClothSystem()
	clothSys.Initialize(w)

	windSys := NewWindSystem(WithWindClothSystem(clothSys))
	windSys.Initialize(w)
	windSys.Update(w, 0.1)

	wc = teishoku.GetComponent[WindControllerComponent](w, windEnt)
	gc = teishoku.GetComponent[GrassControllerComponent](w, grassCtrlEnt)
	fc = teishoku.GetComponent[FoliageControllerComponent](w, folCtrlEnt)
	cc := teishoku.GetComponent[ClothComponent](w, clothEnt)

	if math.Abs(gc.WindDirection.X-0.6) > 1e-6 || math.Abs(gc.WindDirection.Y-0.8) > 1e-6 {
		t.Fatalf("grass WindDirection not synced: %+v", gc.WindDirection)
	}
	if math.Abs(fc.WindDirection.X-0.6) > 1e-6 || math.Abs(fc.WindDirection.Y-0.8) > 1e-6 {
		t.Fatalf("foliage WindDirection not synced: %+v", fc.WindDirection)
	}
	if math.Abs(cc.WindDirection.X-0.6) > 1e-6 || math.Abs(cc.WindDirection.Y-0.8) > 1e-6 {
		t.Fatalf("cloth WindDirection not synced: %+v", cc.WindDirection)
	}
	if len(gc.ExternalForceSources) != 1 || len(fc.ExternalForceSources) != 1 || len(clothSys.forceSources) != 1 {
		t.Fatalf("ForceSources not synced across grass/foliage/cloth: %d/%d/%d",
			len(gc.ExternalForceSources), len(fc.ExternalForceSources), len(clothSys.forceSources))
	}
	if len(gc.StrongWindGusts) != 1 || len(fc.StrongWindGusts) != 1 || len(clothSys.windGusts) != 1 {
		t.Fatalf("Gusts not synced across grass/foliage/cloth: %d/%d/%d",
			len(gc.StrongWindGusts), len(fc.StrongWindGusts), len(clothSys.windGusts))
	}

	// EffectiveWindAt at gust center should be stronger than base ambient EffectiveWind.
	baseWind := wc.EffectiveWind()
	gustWind := wc.EffectiveWindAt(V(40, 50))
	if gustWind.Length() <= baseWind.Length() {
		t.Fatalf("expected EffectiveWindAt inside gust (%v) > EffectiveWind (%v)", gustWind.Length(), baseWind.Length())
	}

	// Advance past gust duration -> expires cleanly in WindController and synced targets.
	windSys.Update(w, 0.5)
	if len(wc.Gusts) != 0 || len(gc.StrongWindGusts) != 0 || len(fc.StrongWindGusts) != 0 || len(clothSys.windGusts) != 0 {
		t.Fatalf("expected expired gusts to clear everywhere, got %d/%d/%d/%d",
			len(wc.Gusts), len(gc.StrongWindGusts), len(fc.StrongWindGusts), len(clothSys.windGusts))
	}

	// Test GrassControllerSystem auto-pruning dead blade from quadtree on despawn.
	grassSys := NewGrassControllerSystem()
	grassSys.Initialize(w)
	grassSys.Update(w, 1.0/60.0)
	w.RemoveEntity(blade2)
	grassSys.Update(w, 1.0/60.0)

	remaining := gc.Quadtree.Query(gc.Quadtree.Bounds())
	if len(remaining) != 1 || remaining[0] != blade1 {
		t.Fatalf("expected auto-prune to leave only blade1 in quadtree, got %+v", remaining)
	}
}

func TestWeatherSystemRainSnowFogAndWindCoupling(t *testing.T) {
	w := teishoku.NewWorld(32)

	// Set strong rightward wind.
	windEnt := teishoku.NewBuilder[WindControllerComponent](w).NewEntityWith(
		NewWindControllerComponent(
			WithWindDirection(1, 0),
			WithWindStrength(1.4),
			WithWindTurbulence(0.0),
		),
	)

	var updateCalls, afterDrawCalls int
	weatherEnt := teishoku.NewBuilder[WeatherComponent](w).NewEntityWith(
		NewWeatherComponent(
			WithWeatherType(WeatherRain, 0.9),
			WithWeatherTransitionSpeed(4.0),
			WithWeatherLimits(80, 9, 24),
			WithWeatherOnUpdate(func(_ *teishoku.World, _ teishoku.Entity, _ *WeatherComponent, _ float64) {
				updateCalls++
			}),
			WithWeatherOnAfterDraw(func(_ *teishoku.World, _ teishoku.Entity, _ *WeatherComponent, _ *BatchRenderer) {
				afterDrawCalls++
			}),
		),
	)

	ws := NewWeatherSystem()
	ws.Initialize(w)

	for range 15 {
		ws.Update(w, 1.0/60.0)
	}

	wc := teishoku.GetComponent[WeatherComponent](w, weatherEnt)
	if !wc.initialized {
		t.Fatal("expected WeatherComponent to be initialized")
	}
	if updateCalls != 15 {
		t.Fatalf("expected 15 OnUpdate calls, got %d", updateCalls)
	}

	// Rain streaks should move rightward (vx > 0) and downward (vy > 0) with non-zero slant rotation.
	if wc.precip[0].vx <= 0 || wc.precip[0].vy <= 0 {
		t.Fatalf("expected rain to slant with rightward wind, got vx=%v vy=%v", wc.precip[0].vx, wc.precip[0].vy)
	}
	if wc.precip[0].rotation == 0 {
		t.Fatal("expected wind-driven rain to have non-zero slant angle")
	}

	// Ground ripples should spawn during rain.
	activeRipples := 0
	for _, r := range wc.ripples {
		if r.active {
			activeRipples++
		}
	}
	if activeRipples == 0 {
		t.Fatal("expected active ground ripples during rain")
	}

	// Flip wind leftward and verify rain velocity flips leftward too.
	wind := teishoku.GetComponent[WindControllerComponent](w, windEnt)
	wind.SetDirection(V(-1, 0))
	ws.Update(w, 1.0/60.0)
	if wc.precip[0].vx >= 0 {
		t.Fatalf("expected rain vx < 0 after reversing wind, got %v", wc.precip[0].vx)
	}

	// Draw rain + ripples + fog through BatchRenderer with fallback whiteDot.
	screen := ebiten.NewImage(256, 256)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()
	rdr.Begin(screen)
	ws.Draw(w, rdr)
	rdr.Flush()
	if afterDrawCalls != 1 {
		t.Fatalf("expected 1 OnAfterDraw call, got %d", afterDrawCalls)
	}

	// Cross-fade to WeatherSnow and verify transition completes and flakes spin/drift.
	wc.SetWeather(WeatherSnow, 0.85)
	for range 45 {
		ws.Update(w, 1.0/30.0)
	}
	if wc.Type != WeatherSnow || wc.Intensity < 0.8 {
		t.Fatalf("expected transition to WeatherSnow (intensity>=0.8), got type=%v intensity=%v", wc.Type, wc.Intensity)
	}
	rotBefore := wc.precip[0].rotation
	ws.Update(w, 0.1)
	if wc.precip[0].rotation == rotBefore && wc.precip[0].rotSpeed != 0 {
		t.Fatal("expected snowflake rotation to advance")
	}

	// Draw snow + fog.
	rdr.Begin(screen)
	ws.Draw(w, rdr)
	rdr.Flush()

	// Cross-fade to WeatherFog with explicit custom SetFog override.
	wc.SetWeather(WeatherFog, 0.8)
	wc.SetFog(0.65, color.RGBA{R: 180, G: 200, B: 215, A: 255})
	fogXBefore := wc.fogBanks[0].x
	for range 20 {
		ws.Update(w, 1.0/30.0)
	}
	if wc.fogBanks[0].x == fogXBefore {
		t.Fatal("expected fog banks to drift with wind")
	}
}

func TestWeatherZoneFilterAndDynamicThunder(t *testing.T) {
	w := teishoku.NewWorld(16)
	cam := NewCameraComponent(640, 360, WithCameraPosition(V(320, 180)))
	teishoku.AddResource(w.Resources(), &ActiveCamera{
		ViewMatrix:     cam.ViewMatrix(),
		InvViewMatrix:  cam.InvViewMatrix(),
		ViewBounds:     cam.ViewBounds(),
		Position:       cam.Position,
		Zoom:           cam.Zoom,
		ViewportWidth:  cam.ViewportWidth,
		ViewportHeight: cam.ViewportHeight,
		HasCamera:      true,
	})

	var thunderStrikes int
	var lastThunderIntensity float64
	allowZone := false

	weatherEnt := teishoku.NewBuilder[WeatherComponent](w).NewEntityWith(
		NewWeatherComponent(
			WithWeatherType(WeatherStorm, 0.9),
			WithWeatherLimits(80, 12, 24),
			WithWeatherZoneFilter(func(x, y float64) float64 {
				if !allowZone {
					return 0.0
				}
				if x < 360 {
					return 1.0
				}
				return 0.0
			}),
			WithWeatherThunder(true),
			WithWeatherOnThunder(func(intensity float64) {
				thunderStrikes++
				lastThunderIntensity = intensity
			}),
		),
	)

	ws := NewWeatherSystem()
	ws.Initialize(w)
	ws.Update(w, 1.0/60.0)

	screen := ebiten.NewImage(640, 360)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()

	// 1. When ZoneFilter returns 0 everywhere, nothing is submitted to BatchRenderer.
	rdr.Begin(screen)
	ws.Draw(w, rdr)
	if len(rdr.vertices) != 0 {
		t.Fatalf("expected 0 vertices when ZoneFilter masks out entire viewport, got %d", len(rdr.vertices))
	}
	rdr.Flush()

	// 2. Enable left-half zone (camera center is at x=320 < 360) -> draws localized weather + triggers thunder!
	allowZone = true
	wc := teishoku.GetComponent[WeatherComponent](w, weatherEnt)
	maxLightning := 0.0
	for range 700 { // ~11.67 seconds at 60Hz, guaranteed past 4.5..9.5s cooldown
		ws.Update(w, 1.0/60.0)
		if wc.LightningAlpha > maxLightning {
			maxLightning = wc.LightningAlpha
		}
	}
	if thunderStrikes == 0 {
		t.Fatal("expected ThunderEnabled storm to trigger OnThunder at least once within 11.6s")
	}
	if lastThunderIntensity <= 0 || lastThunderIntensity > 1.0 {
		t.Fatalf("expected thunder intensity in (0..1], got %v", lastThunderIntensity)
	}
	if maxLightning <= 0.4 {
		t.Fatalf("expected visible LightningAlpha peak > 0.4, got %v", maxLightning)
	}

	// Draw localized storm with active lightning flash.
	wc.LightningAlpha = 0.85
	rdr.Begin(screen)
	ws.Draw(w, rdr)
	if len(rdr.vertices) == 0 {
		t.Fatal("expected localized storm + fog + lightning to emit vertices")
	}
	rdr.Flush()
}

func BenchmarkWeatherUpdate(b *testing.B) {
	w := teishoku.NewWorld(16)
	cam := NewCameraComponent(1280, 720, WithCameraPosition(V(640, 360)))
	teishoku.AddResource(w.Resources(), &ActiveCamera{
		ViewMatrix:     cam.ViewMatrix(),
		InvViewMatrix:  cam.InvViewMatrix(),
		ViewBounds:     cam.ViewBounds(),
		Position:       cam.Position,
		Zoom:           cam.Zoom,
		ViewportWidth:  cam.ViewportWidth,
		ViewportHeight: cam.ViewportHeight,
		HasCamera:      true,
	})
	teishoku.NewBuilder[WindControllerComponent](w).NewEntityWith(
		NewWindControllerComponent(WithWindStrength(0.9)),
	)
	teishoku.NewBuilder[WeatherComponent](w).NewEntityWith(
		NewWeatherComponent(WithWeatherType(WeatherStorm, 0.9)),
	)

	ws := NewWeatherSystem()
	ws.Initialize(w)
	// Warm up one frame to pre-allocate weather slices.
	ws.Update(w, 1.0/60.0)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		ws.Update(w, 1.0/60.0)
	}
}

func TestGrassAndFoliageWindPhaseMonotonic(t *testing.T) {
	w := teishoku.NewWorld(32)

	grassInit := NewGrassControllerComponent(
		w, nil, 128, 128, 0, 0,
		WithEmptyGrassArea(),
		WithGrassWindSpeed(1.2),
		WithGrassWindForce(0.6),
	)
	grassCtrlEnt := teishoku.NewBuilder[GrassControllerComponent](w).NewEntityWith(*grassInit)
	blade := teishoku.NewBuilder3[TransformComponent, SpriteComponent, GrassComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 32, Y: 32}, Scale: Point{X: 1, Y: 1}},
		NewSpriteComponent(0, 8, 16),
		GrassComponent{SwaySeed: 0.7},
	)
	teishoku.GetComponent[GrassControllerComponent](w, grassCtrlEnt).RegisterBlade(blade, V(32, 32))

	folInit := NewFoliageControllerComponent(
		WithFoliageWindSpeed(1.5),
		WithFoliageWindForce(14.0),
	)
	folCtrlEnt := teishoku.NewBuilder[FoliageControllerComponent](w).NewEntityWith(*folInit)
	teishoku.NewBuilder4[TransformComponent, SpriteComponent, MeshComponent, FoliageComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 64, Y: 64}, Scale: Point{X: 1, Y: 1}},
		NewSpriteComponent(0, 32, 32),
		MeshComponent{MeshType: MeshTypeGrid, Cols: 3, Rows: 3, IsDirty: true},
		NewFoliageComponent(1.1, V(0.5, 1.0)),
	)

	grassSys := NewGrassControllerSystem()
	grassSys.Initialize(w)
	folSys := NewFoliageSystem()
	folSys.Initialize(w)

	gc := teishoku.GetComponent[GrassControllerComponent](w, grassCtrlEnt)
	fc := teishoku.GetComponent[FoliageControllerComponent](w, folCtrlEnt)

	// Start with large elapsed WindTime to prove WindSpeed drops no longer cause massive phase reversals.
	gc.WindTime = 120.0
	fc.WindTime = 120.0

	const dt = 1.0 / 60.0
	prevGrassPhase := gc.WindPhase
	prevFolPhase := fc.WindPhase

	for frame := range 240 {
		// Strongly oscillating WindSpeed between 0.08 and 3.6.
		osc := 1.84 + 1.76*math.Sin(float64(frame)*0.17)
		if frame%40 == 20 {
			osc = 0.08 // abrupt gust drop
		}
		gc.WindSpeed = osc
		fc.WindSpeed = osc

		grassSys.Update(w, dt)
		folSys.Update(w, dt)

		if gc.WindPhase < prevGrassPhase {
			t.Fatalf("frame %d: grass WindPhase moved backward: %v -> %v", frame, prevGrassPhase, gc.WindPhase)
		}
		if fc.WindPhase < prevFolPhase {
			t.Fatalf("frame %d: foliage WindPhase moved backward: %v -> %v", frame, prevFolPhase, fc.WindPhase)
		}
		expectedStep := dt * osc
		if math.Abs((gc.WindPhase-prevGrassPhase)-expectedStep) > 1e-9 {
			t.Fatalf("frame %d: grass WindPhase step mismatch: got %v want %v", frame, gc.WindPhase-prevGrassPhase, expectedStep)
		}
		if math.Abs((fc.WindPhase-prevFolPhase)-expectedStep) > 1e-9 {
			t.Fatalf("frame %d: foliage WindPhase step mismatch: got %v want %v", frame, fc.WindPhase-prevFolPhase, expectedStep)
		}

		prevGrassPhase = gc.WindPhase
		prevFolPhase = fc.WindPhase
	}

	if gc.WindPhase <= 0 || fc.WindPhase <= 0 {
		t.Fatalf("expected positive accumulated WindPhase, got grass=%v foliage=%v", gc.WindPhase, fc.WindPhase)
	}
}

func TestWeatherSmoothFogFadeAndForkedLightning(t *testing.T) {
	w := teishoku.NewWorld(16)
	cam := NewCameraComponent(640, 360, WithCameraPosition(V(320, 180)))
	teishoku.AddResource(w.Resources(), &ActiveCamera{
		ViewMatrix:     cam.ViewMatrix(),
		InvViewMatrix:  cam.InvViewMatrix(),
		ViewBounds:     cam.ViewBounds(),
		Position:       cam.Position,
		Zoom:           cam.Zoom,
		ViewportWidth:  cam.ViewportWidth,
		ViewportHeight: cam.ViewportHeight,
		HasCamera:      true,
	})

	zoneVal := 1.0
	var strikePositions []Vector
	var thunderCount int

	weatherEnt := teishoku.NewBuilder[WeatherComponent](w).NewEntityWith(
		NewWeatherComponent(
			WithWeatherType(WeatherStorm, 0.95),
			WithWeatherLimits(60, 12, 16),
			WithWeatherThunder(true),
			WithWeatherZoneFilter(func(x, y float64) float64 {
				return zoneVal
			}),
			WithWeatherOnLightningStrike(func(pos Vector, intensity float64) {
				strikePositions = append(strikePositions, pos)
			}),
			WithWeatherOnThunder(func(intensity float64) {
				thunderCount++
			}),
		),
	)

	ws := NewWeatherSystem()
	ws.Initialize(w)
	const dt = 1.0 / 60.0

	// Frame 1: fog banks must smoothly fade in from 0, never popping directly to 1.0.
	ws.Update(w, dt)
	wc := teishoku.GetComponent[WeatherComponent](w, weatherEnt)
	if !wc.LightningBoltsEnabled {
		t.Fatal("expected LightningBoltsEnabled to default to true when ThunderEnabled is true")
	}
	for i, b := range wc.fogBanks {
		if b.visAlpha > 0.1 {
			t.Fatalf("fogBank[%d] popped on frame 1: visAlpha=%v (expected <= 0.1)", i, b.visAlpha)
		}
	}

	// Advance 2 seconds -> banks inside the lattice interior should smoothly ramp up.
	for range 120 {
		ws.Update(w, dt)
	}
	maxVisAfterRamp := 0.0
	for _, b := range wc.fogBanks {
		if b.visAlpha > maxVisAfterRamp {
			maxVisAfterRamp = b.visAlpha
		}
	}
	if maxVisAfterRamp < 0.6 {
		t.Fatalf("expected fog banks to smoothly fade in to >= 0.6, got max visAlpha=%v", maxVisAfterRamp)
	}

	// Disable zone -> banks must smoothly fade out rather than snapping instantly to 0.
	zoneVal = 0.0
	ws.Update(w, dt)
	maxVisOneFrameLater := 0.0
	for _, b := range wc.fogBanks {
		if b.visAlpha > maxVisOneFrameLater {
			maxVisOneFrameLater = b.visAlpha
		}
	}
	if maxVisOneFrameLater <= 0.4 || maxVisOneFrameLater >= maxVisAfterRamp {
		t.Fatalf("expected gradual fog fade-out on frame 1 after leaving zone, before=%v after1Frame=%v", maxVisAfterRamp, maxVisOneFrameLater)
	}

	// Verify smooth FogColor transition when switching weather types.
	prevFogR := wc.currentFogR
	wc.SetWeather(WeatherSnow, 0.9)
	ws.Update(w, dt)
	targetR := float64(wc.FogColor.R) / 255.0
	if math.Abs(wc.currentFogR-targetR) < 1e-4 || wc.currentFogR == prevFogR {
		t.Fatalf("expected FogColor to lerp smoothly (not snap), prevR=%v currR=%v targetR=%v", prevFogR, wc.currentFogR, targetR)
	}

	// Test manual TriggerLightning API.
	targetPos := V(410, 250)
	wc.TriggerLightning(targetPos, 0.92)
	gotPos, ok := wc.LastStrikePos()
	if !ok || gotPos != targetPos {
		t.Fatalf("expected LastStrikePos=(%v, true), got (%v, %v)", targetPos, gotPos, ok)
	}
	if len(wc.lightningSegs) < 12 {
		t.Fatalf("expected forked lightning bolt with trunk+branches (>=12 segs), got %d", len(wc.lightningSegs))
	}
	trunkCount, branchCount := 0, 0
	for _, seg := range wc.lightningSegs {
		if seg.isBranch {
			branchCount++
		} else {
			trunkCount++
		}
	}
	if trunkCount < 10 || branchCount < 4 {
		t.Fatalf("expected trunk>=10 and branches>=4, got trunk=%d branch=%d", trunkCount, branchCount)
	}
	if len(strikePositions) == 0 || strikePositions[len(strikePositions)-1] != targetPos {
		t.Fatalf("expected OnLightningStrike callback with %v, got %+v", targetPos, strikePositions)
	}

	// Render the active forked lightning bolt through BatchRenderer.
	screen := ebiten.NewImage(640, 360)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()
	rdr.Begin(screen)
	ws.Draw(w, rdr)
	if len(rdr.vertices) == 0 {
		t.Fatal("expected active forked lightning bolt to emit additive vertices")
	}
	rdr.Flush()

	// Test localized storm auto-strike strictly inside zone >= 0.45.
	wc.SetWeather(WeatherStorm, 1.0)
	wc.Type = WeatherStorm
	wc.Intensity = 1.0
	wc.lightningActive = false
	wc.hasStrikeBolt = false
	wc.LightningAlpha = 0
	wc.ZoneFilter = func(x, y float64) float64 {
		if x >= 80 && x <= 280 && y >= 70 && y <= 240 {
			return 0.9
		}
		return 0.0
	}
	strikePositions = strikePositions[:0]
	for range 700 {
		ws.Update(w, dt)
	}
	if len(strikePositions) == 0 {
		t.Fatal("expected localized storm to auto-trigger at least one forked lightning strike")
	}
	for _, sp := range strikePositions {
		if wc.ZoneFilter(sp.X, sp.Y) < 0.45 {
			t.Fatalf("auto-strike landed outside storm zone (>=0.45): pos=%v weight=%v", sp, wc.ZoneFilter(sp.X, sp.Y))
		}
	}

	// Test distant muted thunder when viewport has no zoneWeight >= 0.45 (e.g. 0.20 everywhere).
	wc.lightningActive = false
	wc.hasStrikeBolt = false
	wc.LightningAlpha = 0
	wc.thunderCooldown = 0.02
	wc.ZoneFilter = func(x, y float64) float64 { return 0.20 }
	strikePositions = strikePositions[:0]
	thunderBefore := thunderCount
	ws.Update(w, 0.05)
	if len(strikePositions) != 0 || wc.hasStrikeBolt {
		t.Fatalf("expected no visual bolt when zoneWeight < 0.45, got strikes=%d hasStrikeBolt=%v", len(strikePositions), wc.hasStrikeBolt)
	}
	if thunderCount <= thunderBefore {
		t.Fatal("expected distant muted OnThunder callback when center zoneWeight > 0.05")
	}
}

func TestGrassPerlinWindProducesLivelyRollingMotion(t *testing.T) {
	w := teishoku.NewWorld(256)

	localBoostFn := func(x, y float64) float64 {
		if x >= 400 {
			return 1.2
		}
		return 0.0
	}

	windEnt := teishoku.NewBuilder[WindControllerComponent](w).NewEntityWith(
		NewWindControllerComponent(
			WithWindDirection(1, 0),
			WithWindStrength(0.55),
			WithWindSpeed(1.0),
			WithWindLocalBoost(localBoostFn),
		),
	)

	grassInit := NewGrassControllerComponent(
		w, nil, 800, 256, 0, 0,
		WithEmptyGrassArea(),
	)
	grassCtrlEnt := teishoku.NewBuilder[GrassControllerComponent](w).NewEntityWith(*grassInit)
	gc := teishoku.GetComponent[GrassControllerComponent](w, grassCtrlEnt)

	bladeBuilder := teishoku.NewBuilder3[TransformComponent, SpriteComponent, GrassComponent](w)
	var calmBlades, stormBlades []teishoku.Entity
	for i := range 16 {
		cx := 40.0 + float64(i)*20.0 // 40..340 (calm meadow, LocalWindBoost=0)
		sx := 440.0 + float64(i)*20.0 // 440..740 (storm zone, LocalWindBoost=1.2)
		seed := float64(i) * 0.41

		cb := bladeBuilder.NewEntityWith(
			TransformComponent{Position: Point{X: cx, Y: 120}, Scale: Point{X: 1, Y: 1}},
			NewSpriteComponent(0, 8, 16),
			GrassComponent{SwaySeed: seed},
		)
		gc.RegisterBlade(cb, V(cx, 120))
		calmBlades = append(calmBlades, cb)

		sb := bladeBuilder.NewEntityWith(
			TransformComponent{Position: Point{X: sx, Y: 120}, Scale: Point{X: 1, Y: 1}},
			NewSpriteComponent(0, 8, 16),
			GrassComponent{SwaySeed: seed},
		)
		gc.RegisterBlade(sb, V(sx, 120))
		stormBlades = append(stormBlades, sb)
	}

	// Also verify FoliageControllerComponent receives LocalWindBoost auto-sync and boosts storm bushes.
	folInit := NewFoliageControllerComponent()
	teishoku.NewBuilder[FoliageControllerComponent](w).NewEntityWith(*folInit)
	folBuilder := teishoku.NewBuilder4[TransformComponent, SpriteComponent, MeshComponent, FoliageComponent](w)
	calmBush := folBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 120, Y: 120}, Scale: Point{X: 1, Y: 1}},
		NewSpriteComponent(0, 32, 32),
		MeshComponent{MeshType: MeshTypeGrid, Cols: 3, Rows: 3, IsDirty: true},
		NewFoliageComponent(0.7, V(0.5, 1.0)),
	)
	stormBush := folBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 520, Y: 120}, Scale: Point{X: 1, Y: 1}},
		NewSpriteComponent(0, 32, 32),
		MeshComponent{MeshType: MeshTypeGrid, Cols: 3, Rows: 3, IsDirty: true},
		NewFoliageComponent(0.7, V(0.5, 1.0)),
	)

	windSys := NewWindSystem()
	grassSys := NewGrassControllerSystem()
	folSys := NewFoliageSystem()
	windSys.Initialize(w)
	grassSys.Initialize(w)
	folSys.Initialize(w)

	// Verify EffectiveWindAt reflects world-space LocalWindBoost.
	wc := teishoku.GetComponent[WindControllerComponent](w, windEnt)
	calmWind := wc.EffectiveWindAt(V(120, 120))
	stormWind := wc.EffectiveWindAt(V(520, 120))
	if stormWind.Length() <= calmWind.Length()+1.0 {
		t.Fatalf("expected EffectiveWindAt in storm zone (%v) to exceed calm zone (%v) by >= 1.0", stormWind.Length(), calmWind.Length())
	}

	const dt = 1.0 / 60.0
	calmMin, calmMax := math.MaxFloat64, -math.MaxFloat64
	calmAbsSum, stormAbsSum := 0.0, 0.0
	calmPeak, stormPeak := 0.0, 0.0
	calmBushMaxDisp, stormBushMaxDisp := 0.0, 0.0
	samples := 0

	for frame := range 180 {
		windSys.Update(w, dt)
		grassSys.Update(w, dt)
		folSys.Update(w, dt)

		if frame < 20 {
			continue // allow initial sway lerp to settle
		}
		for _, e := range calmBlades {
			g := teishoku.GetComponent[GrassComponent](w, e)
			sway := g.CurrentSway
			if sway < calmMin {
				calmMin = sway
			}
			if sway > calmMax {
				calmMax = sway
			}
			a := math.Abs(sway)
			calmAbsSum += a
			if a > calmPeak {
				calmPeak = a
			}
		}
		for _, e := range stormBlades {
			g := teishoku.GetComponent[GrassComponent](w, e)
			a := math.Abs(g.CurrentSway)
			stormAbsSum += a
			if a > stormPeak {
				stormPeak = a
			}
		}
		samples += len(calmBlades)

		cbMesh := teishoku.GetComponent[MeshComponent](w, calmBush)
		sbMesh := teishoku.GetComponent[MeshComponent](w, stormBush)
		for v := range cbMesh.Vertices {
			if d := math.Abs(float64(cbMesh.Vertices[v].DstX - cbMesh.BaseVertices[v].DstX)); d > calmBushMaxDisp {
				calmBushMaxDisp = d
			}
			if d := math.Abs(float64(sbMesh.Vertices[v].DstX - sbMesh.BaseVertices[v].DstX)); d > stormBushMaxDisp {
				stormBushMaxDisp = d
			}
		}
	}

	calmSpan := calmMax - calmMin
	calmAvg := calmAbsSum / float64(samples)
	stormAvg := stormAbsSum / float64(samples)

	if calmSpan <= 0.08 {
		t.Fatalf("expected lively rolling Perlin sway at default 0.55 wind (span > 0.08 rad), got span=%v (min=%v max=%v)", calmSpan, calmMin, calmMax)
	}
	if stormAvg <= calmAvg*1.45 {
		t.Fatalf("expected storm zone grass (LocalWindBoost=1.2) to sway significantly stronger than calm meadow: stormAvg=%v calmAvg=%v", stormAvg, calmAvg)
	}
	if stormPeak <= calmPeak*1.25 {
		t.Fatalf("expected storm zone peak sway (%v) to significantly exceed calm peak sway (%v)", stormPeak, calmPeak)
	}
	if stormBushMaxDisp <= calmBushMaxDisp*1.4 {
		t.Fatalf("expected storm zone foliage bush displacement (%v) to exceed calm bush (%v)", stormBushMaxDisp, calmBushMaxDisp)
	}
}

func TestWeatherRipplesSpawnReliablyInPartialZone(t *testing.T) {
	w := teishoku.NewWorld(32)
	cam := NewCameraComponent(1000, 600, WithCameraPosition(V(500, 300)))
	teishoku.AddResource(w.Resources(), &ActiveCamera{
		ViewMatrix:     cam.ViewMatrix(),
		InvViewMatrix:  cam.InvViewMatrix(),
		ViewBounds:     cam.ViewBounds(),
		Position:       cam.Position,
		Zoom:           cam.Zoom,
		ViewportWidth:  cam.ViewportWidth,
		ViewportHeight: cam.ViewportHeight,
		HasCamera:      true,
	})

	// Storm zone occupies only 15% of the viewport width (x in [0..150)).
	stormZone := func(x, y float64) float64 {
		if x >= 0 && x < 150 {
			return 1.0
		}
		return 0.0
	}

	teishoku.NewBuilder[WindControllerComponent](w).NewEntityWith(
		NewWindControllerComponent(
			WithWindDirection(1, 0),
			WithWindStrength(0.6),
			WithWindTurbulence(0.0),
			WithWindLocalBoost(func(x, y float64) float64 {
				if x < 150 {
					return 1.4
				}
				return 0.0
			}),
		),
	)

	weatherEnt := teishoku.NewBuilder[WeatherComponent](w).NewEntityWith(
		NewWeatherComponent(
			WithWeatherType(WeatherStorm, 0.95),
			WithWeatherLimits(240, 12, 48),
			WithWeatherZoneFilter(stormZone),
		),
	)

	ws := NewWeatherSystem()
	ws.Initialize(w)

	const dt = 1.0 / 60.0
	for range 60 {
		ws.Update(w, dt)
	}

	wc := teishoku.GetComponent[WeatherComponent](w, weatherEnt)
	activeRipples := 0
	for _, r := range wc.ripples {
		if !r.active {
			continue
		}
		activeRipples++
		if stormZone(r.x, r.y) <= 0.01 {
			t.Fatalf("ripple spawned outside partial 15%% storm zone at (%v, %v)", r.x, r.y)
		}
	}
	if activeRipples < 6 {
		t.Fatalf("expected ripples to spawn reliably in 15%% partial zone (>=6 active), got %d", activeRipples)
	}

	// Verify active rain streaks move diagonally and receive stronger slant inside the local storm wind zone.
	activeCount := int(math.Ceil(float64(len(wc.precip)) * Clamp(wc.Intensity, 0.0, 1.0)))
	inZoneCount, outZoneCount := 0, 0
	inZoneVxSum, outZoneVxSum := 0.0, 0.0
	for i := range activeCount {
		p := wc.precip[i]
		if !p.active || p.vy <= 0 || p.vx <= 0 {
			t.Fatalf("expected active diagonal rain streak[%d], got active=%v vx=%v vy=%v", i, p.active, p.vx, p.vy)
		}
		if p.x >= 0 && p.x < 150 {
			inZoneCount++
			inZoneVxSum += p.vx
		} else if p.x > 200 {
			outZoneCount++
			outZoneVxSum += p.vx
		}
	}
	if inZoneCount > 0 && outZoneCount > 0 {
		inAvg := inZoneVxSum / float64(inZoneCount)
		outAvg := outZoneVxSum / float64(outZoneCount)
		if inAvg <= outAvg*1.3 {
			t.Fatalf("expected rain slant vx inside boosted storm zone (%v) > outside (%v)", inAvg, outAvg)
		}
	}

	// Verify steady-state zero allocations during WeatherSystem.Update.
	allocs := testing.AllocsPerRun(50, func() {
		ws.Update(w, dt)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op in steady-state WeatherSystem.Update, got %v", allocs)
	}

	// Verify Draw emits vertices cleanly (mist veil, ripples + splash crowns, rain streaks).
	screen := ebiten.NewImage(1000, 600)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()
	rdr.Begin(screen)
	ws.Draw(w, rdr)
	if len(rdr.vertices) == 0 {
		t.Fatal("expected WeatherSystem.Draw to emit vertices for localized storm rain and splashes")
	}
	rdr.Flush()
}

func TestOrderableLightningBoltDepthSorting(t *testing.T) {
	w := teishoku.NewWorld(64)
	tm := NewTextureManager()
	texID := tm.Add(ebiten.NewImage(16, 16))
	teishoku.AddResource(w.Resources(), tm)
	teishoku.AddResource(w.Resources(), &ActiveCamera{
		HasCamera: true,
		ViewBounds: Rectangle{
			Min: V(0, 0),
			Max: V(640, 360),
		},
	})

	// Spawn a background tree (Y=160) and a foreground tree (Y=240) on Z=1.
	b := teishoku.NewBuilder3[TransformComponent, SpriteComponent, OrderableComponent](w)
	bgTree := b.NewEntityWith(
		TransformComponent{Position: Point{X: 250, Y: 160}, Scale: Point{X: 1, Y: 1}, Z: 1},
		NewSpriteComponent(texID, 16, 16),
		OrderableComponent{AutoSortY: true},
	)
	fgTree := b.NewEntityWith(
		TransformComponent{Position: Point{X: 250, Y: 240}, Scale: Point{X: 1, Y: 1}, Z: 1},
		NewSpriteComponent(texID, 16, 16),
		OrderableComponent{AutoSortY: true},
	)

	// Spawn an orderable weather controller on Z=1 with sparks, scorch, and dynamic light.
	wb := teishoku.NewBuilder[WeatherComponent](w)
	weatherEnt := wb.NewEntityWith(NewWeatherComponent(
		WithWeatherType(WeatherStorm, 1.0),
		WithWeatherOrderableLightning(1),
		WithWeatherLightningSparkTexture(texID),
		WithWeatherScorchDuration(4.0),
	))
	wc := wb.Get(weatherEnt)
	wc.TriggerLightning(V(250, 200), 0.92)

	ws := NewWeatherSystem()
	ws.Initialize(w)
	os := NewOrderedSpriteSystem()
	os.Initialize(w)

	ws.Update(w, 1.0/60.0)
	os.Update(w, 1.0/60.0)

	bgIdx, boltIdx, fgIdx := -1, -1, -1
	for i, e := range os.entries {
		switch {
		case e.kind == orderKindSprite && e.entity == bgTree:
			bgIdx = i
		case e.kind == orderKindLightningBolt && e.entity == weatherEnt:
			boltIdx = i
		case e.kind == orderKindSprite && e.entity == fgTree:
			fgIdx = i
		}
	}
	if bgIdx < 0 || boltIdx < 0 || fgIdx < 0 {
		t.Fatalf("expected bgTree, lightningBolt, and fgTree in ordered entries, got bg=%d bolt=%d fg=%d", bgIdx, boltIdx, fgIdx)
	}
	if !(bgIdx < boltIdx && boltIdx < fgIdx) {
		t.Fatalf("expected sort order bgTree(Y=160) < bolt(Y=200) < fgTree(Y=240), got indices bg=%d bolt=%d fg=%d", bgIdx, boltIdx, fgIdx)
	}

	// Verify Katsu2D Light2DComponent was created and enabled at the strike location.
	lightFilter := teishoku.NewFilter2[TransformComponent, Light2DComponent](w)
	if lightFilter.Count() != 1 {
		t.Fatalf("expected 1 pooled Light2DComponent for lightning strike, got %d", lightFilter.Count())
	}
	lq := lightFilter.Query()
	for lq.Next() {
		_, l := lq.Get()
		if !l.Enabled || l.Intensity <= 0.5 || !l.CastShadows {
			t.Fatalf("expected active shadow-casting lightning light, got enabled=%v intensity=%v castShadows=%v", l.Enabled, l.Intensity, l.CastShadows)
		}
	}

	// Verify Katsu2D ParticleComponent fire/plasma sparks spawned on strike impact.
	particleFilter := teishoku.NewFilter[ParticleComponent](w)
	if particleFilter.Count() < 20 {
		t.Fatalf("expected Katsu2D ParticleComponent fire/plasma sparks (>=20), got %d", particleFilter.Count())
	}

	// Render ground scorch pass, OrderedSpriteSystem bolt, and WeatherSystem cleanly without panics.
	screen := ebiten.NewImage(640, 360)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()
	rdr.Begin(screen)
	ws.GroundPass().Draw(w, rdr)
	os.Draw(w, rdr)
	ws.Draw(w, rdr)
	rdr.Flush()

	// Advance past scorch fade duration (4.0s) and verify scorch + light deactivate cleanly.
	for range 260 {
		ws.Update(w, 1.0/60.0)
	}
	wc = wb.Get(weatherEnt)
	for i := range wc.scorches {
		if wc.scorches[i].active {
			t.Fatalf("expected scorch[%d] to fade out and deactivate after duration, age=%v", i, wc.scorches[i].age)
		}
	}
	lq = lightFilter.Query()
	for lq.Next() {
		_, l := lq.Get()
		if l.Enabled {
			t.Fatal("expected pooled lightning Light2DComponent to disable after scorch cools")
		}
	}
}

func TestLightningWaterStrikeSplashNoScorch(t *testing.T) {
	w := teishoku.NewWorld(64)
	tm := NewTextureManager()
	texID := tm.Add(ebiten.NewImage(16, 16))
	teishoku.AddResource(w.Resources(), tm)
	teishoku.AddResource(w.Resources(), &ActiveCamera{
		HasCamera: true,
		ViewBounds: Rectangle{
			Min: V(0, 0),
			Max: V(640, 360),
		},
	})

	wb := teishoku.NewBuilder[WeatherComponent](w)
	weatherEnt := wb.NewEntityWith(NewWeatherComponent(
		WithWeatherType(WeatherStorm, 1.0),
		WithWeatherOrderableLightning(1),
		WithWeatherLightningSparkTexture(texID),
		WithWeatherWaterFilter(func(x, y float64) bool { return x >= 200 }),
	))
	wc := wb.Get(weatherEnt)
	wc.TriggerLightning(V(300, 200), 0.95)

	if !wc.strikeOnWater {
		t.Fatal("expected strikeOnWater=true when WaterFilter matches strike position")
	}
	for i := range wc.scorches {
		if wc.scorches[i].active {
			t.Fatalf("expected zero burnt scorch marks when lightning strikes water, got active scorch[%d]", i)
		}
	}

	ws := NewWeatherSystem()
	ws.Initialize(w)
	os := NewOrderedSpriteSystem()
	os.Initialize(w)

	ws.Update(w, 1.0/60.0)
	os.Update(w, 1.0/60.0)

	// Verify water splash ParticleComponent droplets spawned.
	particleFilter := teishoku.NewFilter[ParticleComponent](w)
	if particleFilter.Count() < 30 {
		t.Fatalf("expected massive Katsu2D ParticleComponent water splash (>=30 particles), got %d", particleFilter.Count())
	}

	// Verify Light2DComponent is electric cyan-aqua (not warm orange fire).
	lightFilter := teishoku.NewFilter2[TransformComponent, Light2DComponent](w)
	if lightFilter.Count() != 1 {
		t.Fatalf("expected 1 pooled Light2DComponent for water lightning strike, got %d", lightFilter.Count())
	}
	lq := lightFilter.Query()
	for lq.Next() {
		_, l := lq.Get()
		if !l.Enabled || l.Color.B <= l.Color.R {
			t.Fatalf("expected electric aqua/cyan light on water strike, got enabled=%v color=%+v", l.Enabled, l.Color)
		}
	}

	// Render water splash crown + bolt cleanly without panics.
	screen := ebiten.NewImage(640, 360)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()
	rdr.Begin(screen)
	ws.GroundPass().Draw(w, rdr)
	os.Draw(w, rdr)
	ws.Draw(w, rdr)
	rdr.Flush()
}
