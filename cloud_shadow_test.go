package katsu2d

import (
	"image/color"
	"math"
	"testing"

	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

func TestCloudShadowShaderCompileAndDraw(t *testing.T) {
	shader, err := ebiten.NewShader(cloudShadowShaderSrc)
	if err != nil {
		t.Fatalf("cloud_shadow.kage failed to compile: %v", err)
	}
	if shader == nil {
		t.Fatal("expected non-nil compiled cloud shadow shader")
	}

	w := teishoku.NewWorld(16)
	cam := NewCameraComponent(320, 180, WithCameraPosition(V(160, 90)))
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

	cloudEnt := teishoku.NewBuilder[CloudShadowComponent](w).NewEntityWith(
		NewCloudShadowComponent(
			WithCloudShadowOpacity(0.35),
			WithCloudShadowCoverage(0.48),
			WithCloudShadowScale(420),
			WithCloudShadowSoftness(0.16),
			WithCloudShadowSpeed(30),
			WithCloudShadowDirection(1, 0.25),
			WithCloudShadowColor(color.RGBA{R: 16, G: 26, B: 46, A: 255}),
			WithCloudShadowSyncWind(true),
			WithCloudShadowEnabled(true),
		),
	)

	sys := NewCloudShadowSystem()
	sys.Initialize(w)
	sys.Update(w, 1.0/60.0)

	screen := ebiten.NewImage(320, 180)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()
	rdr.Begin(screen)
	rdr.SetViewMatrix(cam.ViewMatrix())
	sys.Draw(w, rdr)
	rdr.Flush()

	// Exercise setters and daylight attenuation path (nighttime = 0 skips draw cleanly).
	cc := teishoku.GetComponent[CloudShadowComponent](w, cloudEnt)
	cc.SetOpacity(0.4)
	cc.SetCoverage(0.5)
	cc.SetDaylightMultiplier(0.0)
	sys.SetDaylightMultiplier(0.5)

	rdr.Begin(screen)
	sys.Draw(w, rdr)
	rdr.Flush()
}

func TestCloudShadowActiveDayNightIntegration(t *testing.T) {
	w := teishoku.NewWorld(16)
	cam := NewCameraComponent(320, 180, WithCameraPosition(V(160, 90)))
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

	adn := &ActiveDayNight{
		TimeOfDay:      12.0,
		DaylightFactor: 0.5,
		Active:         true,
	}
	teishoku.AddResource(w.Resources(), adn)

	teishoku.NewBuilder[CloudShadowComponent](w).NewEntityWith(
		NewCloudShadowComponent(
			WithCloudShadowOpacity(0.40),
			WithCloudShadowCoverage(0.50),
			WithCloudShadowSyncDaylight(true),
		),
	)

	sys := NewCloudShadowSystem()
	sys.Initialize(w)
	sys.Update(w, 1.0/60.0)

	screen := ebiten.NewImage(320, 180)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()

	// DaylightFactor = 0.5 -> Opacity uniform should be 0.40 * 0.5 = 0.20.
	rdr.Begin(screen)
	rdr.SetViewMatrix(cam.ViewMatrix())
	sys.Draw(w, rdr)
	rdr.Flush()

	gotOp, ok := sys.shaderOpts.Uniforms["Opacity"].(float32)
	if !ok {
		t.Fatalf("expected float32 Opacity uniform, got %T", sys.shaderOpts.Uniforms["Opacity"])
	}
	if math.Abs(float64(gotOp)-0.20) > 1e-4 {
		t.Fatalf("expected effective cloud shadow opacity 0.20 with DaylightFactor=0.5, got %v", gotOp)
	}

	// Nighttime (DaylightFactor = 0.0) -> Draw should skip updating Opacity (stays at previous 0.20) and not panic.
	adn.DaylightFactor = 0.0
	sys.shaderOpts.Uniforms["Opacity"] = float32(-1.0)
	rdr.Begin(screen)
	rdr.SetViewMatrix(cam.ViewMatrix())
	sys.Draw(w, rdr)
	rdr.Flush()
	if got := sys.shaderOpts.Uniforms["Opacity"].(float32); got != -1.0 {
		t.Fatalf("expected nighttime ActiveDayNight (DaylightFactor=0) to skip cloud shadow draw, but Opacity became %v", got)
	}
}

func TestCloudShadowMonotonicWindDrift(t *testing.T) {
	w := teishoku.NewWorld(16)
	windEnt := teishoku.NewBuilder[WindControllerComponent](w).NewEntityWith(
		NewWindControllerComponent(
			WithWindDirection(1, 0.2),
			WithWindStrength(0.8),
			WithWindSpeed(1.0),
		),
	)
	cloudEnt := teishoku.NewBuilder[CloudShadowComponent](w).NewEntityWith(
		NewCloudShadowComponent(
			WithCloudShadowSpeed(28.0),
			WithCloudShadowSyncWind(true),
		),
	)

	sys := NewCloudShadowSystem()
	sys.Initialize(w)

	wc := teishoku.GetComponent[WindControllerComponent](w, windEnt)
	cc := teishoku.GetComponent[CloudShadowComponent](w, cloudEnt)
	const dt = 1.0 / 60.0

	prevOffset := cc.Offset()
	for frame := range 180 {
		// Vary wind speed and strength abruptly — integrated offset must advance monotonically.
		wc.Speed = 0.3 + 2.2*math.Abs(math.Sin(float64(frame)*0.11))
		wc.SetStrength(0.2 + 1.5*math.Abs(math.Cos(float64(frame)*0.07)))

		sys.Update(w, dt)
		off := cc.Offset()
		if off.X < prevOffset.X || off.Y < prevOffset.Y {
			t.Fatalf("frame %d: cloud shadow offset moved backward under varying wind: %v -> %v", frame, prevOffset, off)
		}
		prevOffset = off
	}

	if prevOffset.X <= 10.0 {
		t.Fatalf("expected substantial monotonic cloud drift along +X, got %v", prevOffset)
	}
}

func TestCloudShadowWorldLockedUnderCameraPanAndZoom(t *testing.T) {
	const sw, sh = 1280, 720
	worldPoints := []Vector{
		V(0, 0),
		V(520, 340),
		V(1240, -415),
		V(-310, 920),
	}

	cameraConfigs := []struct {
		pos  Vector
		zoom float64
	}{
		{V(640, 360), 1.0},
		{V(1120, -180), 1.0},
		{V(-450, 780), 0.5},
		{V(520, 340), 1.75},
		{V(900, 620), 2.5},
	}

	for _, cfg := range cameraConfigs {
		cam := NewCameraComponent(sw, sh,
			WithCameraPosition(cfg.pos),
			WithCameraZoom(cfg.zoom),
		)
		viewMat := cam.ViewMatrix()
		invMat := cam.InvViewMatrix()

		for _, wp := range worldPoints {
			// Project world point into screen pixel coordinates.
			sx, sy := viewMat.Apply(wp.X, wp.Y)
			// Reconstruct world position using the exact shader formula: CamMin + uv * CamSpan.
			got := cloudShadowWorldPos(invMat, sw, sh, sx, sy)
			if math.Abs(got.X-wp.X) > 1e-6 || math.Abs(got.Y-wp.Y) > 1e-6 {
				t.Fatalf("cam(pos=%v, zoom=%v): world point %v mapped to screen (%v,%v) reconstructed as %v (drift=%v)",
					cfg.pos, cfg.zoom, wp, sx, sy, got, got.Sub(wp))
			}
		}
	}
}

func BenchmarkCloudShadowUpdate(b *testing.B) {
	w := teishoku.NewWorld(16)
	teishoku.NewBuilder[WindControllerComponent](w).NewEntityWith(
		NewWindControllerComponent(WithWindStrength(0.8)),
	)
	teishoku.NewBuilder[CloudShadowComponent](w).NewEntityWith(
		NewCloudShadowComponent(),
	)

	sys := NewCloudShadowSystem()
	sys.Initialize(w)
	sys.Update(w, 1.0/60.0)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sys.Update(w, 1.0/60.0)
	}
}
