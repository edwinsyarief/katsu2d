package katsu2d

import (
	"image/color"
	"math"
	"testing"

	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

func approxEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func approxEqual32(a, b, tol float32) bool {
	d := a - b
	if d < 0 {
		d = -d
	}
	return d <= tol
}

func TestCameraFollowModes(t *testing.T) {
	t.Run("CameraFollowInstant", func(t *testing.T) {
		w := teishoku.NewWorld(16)
		sys := NewCameraSystem()
		sys.Initialize(w)
		sys.Initialize(w) // idempotent guard

		target := teishoku.NewBuilder[TransformComponent](w).NewEntityWith(TransformComponent{
			Position: Point{X: 300, Y: 200},
			Scale:    Point{X: 1, Y: 1},
		})

		camInit := NewCameraComponent(800, 600, WithCameraFollowMode(CameraFollowInstant))
		camInit.FollowEntity(target, V(15, -25))
		camEnt := teishoku.NewBuilder[CameraComponent](w).NewEntityWith(*camInit)

		sys.Update(w, 1.0/60.0)

		cam := teishoku.GetComponent[CameraComponent](w, camEnt)
		if !approxEqual(cam.Position.X, 315, 1e-9) || !approxEqual(cam.Position.Y, 175, 1e-9) {
			t.Fatalf("expected instant follow to snap to (315, 175), got %+v", cam.Position)
		}
		if cam.Velocity != (Vector{}) {
			t.Fatalf("expected zero velocity in instant mode, got %+v", cam.Velocity)
		}

		// Move target and verify instant re-snap.
		tr := teishoku.GetComponent[TransformComponent](w, target)
		tr.Position = Point{X: -120, Y: 440}
		sys.Update(w, 1.0/60.0)

		cam = teishoku.GetComponent[CameraComponent](w, camEnt)
		if !approxEqual(cam.Position.X, -105, 1e-9) || !approxEqual(cam.Position.Y, 415, 1e-9) {
			t.Fatalf("expected instant follow to snap to (-105, 415), got %+v", cam.Position)
		}
	})

	t.Run("CameraFollowSmooth", func(t *testing.T) {
		w := teishoku.NewWorld(16)
		sys := NewCameraSystem()
		sys.Initialize(w)

		target := teishoku.NewBuilder[TransformComponent](w).NewEntityWith(TransformComponent{
			Position: Point{X: 400, Y: 300},
			Scale:    Point{X: 1, Y: 1},
		})

		camInit := NewCameraComponent(
			800, 600,
			WithCameraFollowMode(CameraFollowSmooth),
			WithCameraFollowSpeed(8.0),
		)
		camInit.FollowEntity(target, Vector{})
		camEnt := teishoku.NewBuilder[CameraComponent](w).NewEntityWith(*camInit)

		const dt = 1.0 / 60.0
		sys.Update(w, dt)

		cam := teishoku.GetComponent[CameraComponent](w, camEnt)
		alpha := 1.0 - math.Exp(-8.0*dt)
		wantX := 400.0 * alpha
		wantY := 300.0 * alpha
		if !approxEqual(cam.Position.X, wantX, 1e-6) || !approxEqual(cam.Position.Y, wantY, 1e-6) {
			t.Fatalf("expected smooth step to (%.6f, %.6f), got %+v", wantX, wantY, cam.Position)
		}
		if cam.Position.X >= 400 || cam.Position.Y >= 300 {
			t.Fatalf("expected smooth follow not to overshoot on first step, got %+v", cam.Position)
		}

		for range 180 {
			sys.Update(w, dt)
		}
		cam = teishoku.GetComponent[CameraComponent](w, camEnt)
		if !approxEqual(cam.Position.X, 400, 1e-3) || !approxEqual(cam.Position.Y, 300, 1e-3) {
			t.Fatalf("expected smooth follow to converge to (400, 300), got %+v", cam.Position)
		}
	})

	t.Run("CameraFollowSpring", func(t *testing.T) {
		w := teishoku.NewWorld(16)
		sys := NewCameraSystem()
		sys.Initialize(w)

		target := teishoku.NewBuilder[TransformComponent](w).NewEntityWith(TransformComponent{
			Position: Point{X: 500, Y: -200},
			Scale:    Point{X: 1, Y: 1},
		})

		camInit := NewCameraComponent(
			800, 600,
			WithCameraFollowMode(CameraFollowSpring),
			WithCameraSpring(120.0, 16.0),
		)
		camInit.FollowEntity(target, Vector{})
		camEnt := teishoku.NewBuilder[CameraComponent](w).NewEntityWith(*camInit)

		const dt = 1.0 / 60.0
		sys.Update(w, dt)
		cam := teishoku.GetComponent[CameraComponent](w, camEnt)
		if cam.Velocity.X <= 0 || cam.Velocity.Y >= 0 {
			t.Fatalf("expected spring acceleration toward target, got velocity %+v", cam.Velocity)
		}
		if cam.Position.X <= 0 || cam.Position.Y >= 0 {
			t.Fatalf("expected spring movement toward target, got position %+v", cam.Position)
		}

		for range 240 {
			sys.Update(w, dt)
		}
		cam = teishoku.GetComponent[CameraComponent](w, camEnt)
		if !approxEqual(cam.Position.X, 500, 1e-3) || !approxEqual(cam.Position.Y, -200, 1e-3) {
			t.Fatalf("expected spring follow to settle at (500, -200), got %+v", cam.Position)
		}
		if !approxEqual(cam.Velocity.X, 0, 1e-3) || !approxEqual(cam.Velocity.Y, 0, 1e-3) {
			t.Fatalf("expected spring velocity to damp to zero, got %+v", cam.Velocity)
		}
	})

	t.Run("CameraFollowDeadZone", func(t *testing.T) {
		w := teishoku.NewWorld(16)
		sys := NewCameraSystem()
		sys.Initialize(w)

		// Deadzone: 0.1 * 800 = 80px in X, 0.1 * 600 = 60px in Y.
		target := teishoku.NewBuilder[TransformComponent](w).NewEntityWith(TransformComponent{
			Position: Point{X: 450, Y: 330},
			Scale:    Point{X: 1, Y: 1},
		})

		camInit := NewCameraComponent(
			800, 600,
			WithCameraPosition(V(400, 300)),
			WithCameraFollowMode(CameraFollowDeadZone),
			WithCameraDeadZone(V(0.10, 0.10)),
			WithCameraFollowSpeed(8.0),
		)
		camInit.FollowEntity(target, Vector{})
		camEnt := teishoku.NewBuilder[CameraComponent](w).NewEntityWith(*camInit)

		const dt = 1.0 / 60.0
		// Target is at (+50, +30) from camera, well inside (+-80, +-60) deadzone.
		for range 10 {
			sys.Update(w, dt)
		}
		cam := teishoku.GetComponent[CameraComponent](w, camEnt)
		if cam.Position != V(400, 300) || cam.Velocity != (Vector{}) {
			t.Fatalf("expected target inside deadzone not to move camera, got pos=%+v vel=%+v", cam.Position, cam.Velocity)
		}

		// Move target outside deadzone; camera must accelerate smoothly without snapping.
		tr := teishoku.GetComponent[TransformComponent](w, target)
		tr.Position = Point{X: 600, Y: 450}
		sys.Update(w, dt)

		cam = teishoku.GetComponent[CameraComponent](w, camEnt)
		if cam.Velocity.X <= 0 || cam.Velocity.Y <= 0 {
			t.Fatalf("expected positive acceleration when target leaves deadzone, got vel=%+v", cam.Velocity)
		}
		if cam.Position.X <= 400 || cam.Position.X >= 600 {
			t.Fatalf("expected smooth non-snapping advance in X, got %f", cam.Position.X)
		}

		for range 120 {
			sys.Update(w, dt)
		}
		cam = teishoku.GetComponent[CameraComponent](w, camEnt)
		if math.Abs(600-cam.Position.X) > 80.5 || math.Abs(450-cam.Position.Y) > 60.5 {
			t.Fatalf("expected camera to bring target back into/near deadzone, got pos=%+v", cam.Position)
		}
	})

	t.Run("CameraFollowDeadZone_EdgeBraking", func(t *testing.T) {
		w := teishoku.NewWorld(16)
		sys := NewCameraSystem()
		sys.Initialize(w)

		// Target placed inside deadzone so only friction + edge braking acts on initial velocity.
		target := teishoku.NewBuilder[TransformComponent](w).NewEntityWith(TransformComponent{
			Position: Point{X: 1170, Y: 600},
			Scale:    Point{X: 1, Y: 1},
		})

		// World [0..1600] with viewport 800 -> maxX = 1200, brakeDistX = 0.25 * 800 = 200.
		// Position 1170 is 30px from maxX, well inside edge brake zone.
		camBraked := NewCameraComponent(
			800, 600,
			WithCameraPosition(V(1170, 600)),
			WithCameraBounds(NewRectangle(0, 0, 1600, 1200)),
			WithCameraFollowMode(CameraFollowDeadZone),
			WithCameraDeadZone(V(0.10, 0.10)),
		)
		camBraked.EdgeBrakeDistance = 0.25
		camBraked.Velocity = V(300, 0)
		camBraked.FollowEntity(target, Vector{})

		camFree := NewCameraComponent(
			800, 600,
			WithCameraPosition(V(1170, 600)),
			WithCameraFollowMode(CameraFollowDeadZone),
			WithCameraDeadZone(V(0.10, 0.10)),
		)
		camFree.EdgeBrakeDistance = 0
		camFree.Velocity = V(300, 0)
		camFree.FollowEntity(target, Vector{})

		cb := teishoku.NewBuilder[CameraComponent](w)
		entBraked := cb.NewEntityWith(*camBraked)
		entFree := cb.NewEntityWith(*camFree)

		sys.Update(w, 1.0/60.0)

		braked := teishoku.GetComponent[CameraComponent](w, entBraked)
		free := teishoku.GetComponent[CameraComponent](w, entFree)
		if braked.Velocity.X >= free.Velocity.X {
			t.Fatalf("expected edge braking to slow velocity more than unbraked: braked=%f free=%f", braked.Velocity.X, free.Velocity.X)
		}
		if braked.Position.X > 1200 {
			t.Fatalf("expected bounded camera X <= 1200, got %f", braked.Position.X)
		}
	})

	t.Run("ImmediateSnapAndRemovedTarget", func(t *testing.T) {
		w := teishoku.NewWorld(16)
		sys := NewCameraSystem()
		sys.Initialize(w)

		target := teishoku.NewBuilder[TransformComponent](w).NewEntityWith(TransformComponent{
			Position: Point{X: 250, Y: -100},
			Scale:    Point{X: 1, Y: 1},
		})

		camInit := NewCameraComponent(
			800, 600,
			WithCameraFollowMode(CameraFollowSmooth),
			WithCameraFollowSpeed(4.0),
		)
		camInit.FollowEntityImmediate(target, V(10, 20))
		camEnt := teishoku.NewBuilder[CameraComponent](w).NewEntityWith(*camInit)

		// FollowEntityImmediate snaps on the very next update even in smooth mode.
		sys.Update(w, 1.0/60.0)
		cam := teishoku.GetComponent[CameraComponent](w, camEnt)
		if !approxEqual(cam.Position.X, 260, 1e-9) || !approxEqual(cam.Position.Y, -80, 1e-9) {
			t.Fatalf("expected FollowEntityImmediate to snap to (260, -80), got %+v", cam.Position)
		}

		// Move target far away and call SnapToTarget.
		tr := teishoku.GetComponent[TransformComponent](w, target)
		tr.Position = Point{X: 2000, Y: 1500}
		cam.Velocity = V(50, 50)
		cam.SnapToTarget()

		sys.Update(w, 1.0/60.0)
		cam = teishoku.GetComponent[CameraComponent](w, camEnt)
		if !approxEqual(cam.Position.X, 2010, 1e-9) || !approxEqual(cam.Position.Y, 1520, 1e-9) {
			t.Fatalf("expected SnapToTarget to snap to (2010, 1520), got %+v", cam.Position)
		}
		if cam.Velocity != (Vector{}) {
			t.Fatalf("expected SnapToTarget to clear velocity, got %+v", cam.Velocity)
		}

		// Remove target entity while camera still has HasTarget=true -> must not panic or produce NaN.
		w.RemoveEntity(target)
		for range 5 {
			sys.Update(w, 1.0/60.0)
		}
		cam = teishoku.GetComponent[CameraComponent](w, camEnt)
		if !approxEqual(cam.Position.X, 2010, 1e-9) || !approxEqual(cam.Position.Y, 1520, 1e-9) {
			t.Fatalf("expected camera to remain stable after target removal, got %+v", cam.Position)
		}
	})
}

func TestCameraEffectsAndTweens(t *testing.T) {
	t.Run("MoveTo_ZoomTo_RotateTo", func(t *testing.T) {
		w := teishoku.NewWorld(16)
		sys := NewCameraSystem()
		sys.Initialize(w)

		target := teishoku.NewBuilder[TransformComponent](w).NewEntityWith(NewTransformComponent())
		camInit := NewCameraComponent(
			800, 600,
			WithCameraZoom(1.0),
			WithCameraZoomLimits(0.5, 3.0),
		)
		camInit.FollowEntity(target, Vector{})
		camInit.Velocity = V(25, -25)
		camEnt := teishoku.NewBuilder[CameraComponent](w).NewEntityWith(*camInit)

		cam := teishoku.GetComponent[CameraComponent](w, camEnt)
		cam.MoveTo(V(400, -200), 0.5, QuadOut)
		if cam.HasTarget {
			t.Fatal("expected MoveTo to clear HasTarget")
		}
		if cam.Velocity != (Vector{}) {
			t.Fatal("expected MoveTo to reset velocity")
		}

		cam.ZoomTo(5.0, 0.4, Linear) // clamped to MaxZoom=3.0
		cam.RotateTo(1.2, 0.4, CubicInOut)

		sys.Update(w, 0.2)
		cam = teishoku.GetComponent[CameraComponent](w, camEnt)
		if cam.Position.X <= 0 || cam.Position.X >= 400 {
			t.Fatalf("expected intermediate MoveTo X in (0, 400), got %f", cam.Position.X)
		}
		if !approxEqual(cam.Zoom, 2.0, 1e-6) {
			t.Fatalf("expected linear clamped ZoomTo midpoint=2.0, got %f", cam.Zoom)
		}
		if !approxEqual(cam.Rotation, 0.6, 1e-6) {
			t.Fatalf("expected symmetric CubicInOut RotateTo midpoint=0.6, got %f", cam.Rotation)
		}

		sys.Update(w, 0.2)
		cam = teishoku.GetComponent[CameraComponent](w, camEnt)
		if !approxEqual(cam.Zoom, 3.0, 1e-9) {
			t.Fatalf("expected ZoomTo clamped to MaxZoom=3.0, got %f", cam.Zoom)
		}
		if !approxEqual(cam.Rotation, 1.2, 1e-9) {
			t.Fatalf("expected RotateTo completion=1.2, got %f", cam.Rotation)
		}

		sys.Update(w, 0.1)
		cam = teishoku.GetComponent[CameraComponent](w, camEnt)
		if !approxEqual(cam.Position.X, 400, 1e-9) || !approxEqual(cam.Position.Y, -200, 1e-9) {
			t.Fatalf("expected MoveTo completion at (400, -200), got %+v", cam.Position)
		}

		// Zero-duration tween snaps immediately and clamps MinZoom.
		cam.ZoomTo(0.1, 0, Linear)
		cam.MoveTo(V(10, 20), 0, Linear)
		cam.RotateTo(-0.5, 0, Linear)
		if !approxEqual(cam.Zoom, 0.5, 1e-9) {
			t.Fatalf("expected zero-duration ZoomTo to clamp to MinZoom=0.5, got %f", cam.Zoom)
		}
		if cam.Position != V(10, 20) || cam.Rotation != -0.5 {
			t.Fatalf("expected zero-duration MoveTo/RotateTo immediate snap, got pos=%+v rot=%f", cam.Position, cam.Rotation)
		}
	})

	t.Run("BumpZoom_Bump_BumpAngular", func(t *testing.T) {
		w := teishoku.NewWorld(16)
		sys := NewCameraSystem()
		sys.Initialize(w)

		camInit := NewCameraComponent(800, 600, WithCameraZoom(1.0))
		camInit.BumpZoom(0.5)
		camInit.Bump(V(30, -40))
		camEnt := teishoku.NewBuilder[CameraComponent](w).NewEntityWith(*camInit)

		cam := teishoku.GetComponent[CameraComponent](w, camEnt)
		if !approxEqual(cam.BumpZoomValue, 0.5, 1e-9) {
			t.Fatalf("expected initial BumpZoomValue=0.5, got %f", cam.BumpZoomValue)
		}
		if cam.BumpOffset != V(30, -40) {
			t.Fatalf("expected initial BumpOffset=(30, -40), got %+v", cam.BumpOffset)
		}

		// Advance a few frames: values should decay smoothly.
		sys.Update(w, 0.05)
		cam = teishoku.GetComponent[CameraComponent](w, camEnt)
		if cam.BumpZoomValue <= 0 || cam.BumpZoomValue >= 0.5 {
			t.Fatalf("expected decaying BumpZoomValue in (0, 0.5), got %f", cam.BumpZoomValue)
		}
		if cam.BumpOffset.Length() <= 0 || cam.BumpOffset.Length() >= 50 {
			t.Fatalf("expected decaying BumpOffset length in (0, 50), got %f", cam.BumpOffset.Length())
		}

		// Advance until threshold snaps both to exact zero.
		for range 120 {
			sys.Update(w, 0.05)
		}
		cam = teishoku.GetComponent[CameraComponent](w, camEnt)
		if cam.BumpZoomValue != 0 {
			t.Fatalf("expected BumpZoomValue to decay to 0, got %f", cam.BumpZoomValue)
		}
		if cam.BumpOffset != (Vector{}) {
			t.Fatalf("expected BumpOffset to decay to zero, got %+v", cam.BumpOffset)
		}

		// Test BumpAngular direction and decay.
		angle := math.Pi / 3.0
		dist := 20.0
		cam.BumpAngular(angle, dist)
		wantX := math.Cos(angle) * dist
		wantY := math.Sin(angle) * dist
		if !approxEqual(cam.BumpOffset.X, wantX, 1e-9) || !approxEqual(cam.BumpOffset.Y, wantY, 1e-9) {
			t.Fatalf("expected BumpAngular offset (%.6f, %.6f), got %+v", wantX, wantY, cam.BumpOffset)
		}
		for range 120 {
			sys.Update(w, 0.05)
		}
		cam = teishoku.GetComponent[CameraComponent](w, camEnt)
		if cam.BumpOffset != (Vector{}) {
			t.Fatalf("expected BumpAngular offset to decay to zero, got %+v", cam.BumpOffset)
		}
	})

	t.Run("Shake_And_ShakeWithRotation", func(t *testing.T) {
		w := teishoku.NewWorld(16)
		sys := NewCameraSystem()
		sys.Initialize(w)

		camInit := NewCameraComponent(800, 600, WithCameraPosition(V(100, 200)), WithCameraRotation(0.25))
		camEnt := teishoku.NewBuilder[CameraComponent](w).NewEntityWith(*camInit)

		cam := teishoku.GetComponent[CameraComponent](w, camEnt)
		cam.Shake(0.20, 12.0)
		if !cam.IsShaking() {
			t.Fatal("expected IsShaking() == true immediately after Shake")
		}

		sys.Update(w, 0.05)
		cam = teishoku.GetComponent[CameraComponent](w, camEnt)
		if !cam.IsShaking() {
			t.Fatal("expected IsShaking() == true mid-shake")
		}
		if cam.shakeOffset.IsZero() {
			t.Fatal("expected non-zero shakeOffset mid-shake")
		}
		if cam.shakeRot != 0 {
			t.Fatalf("expected shakeRot=0 for positional Shake, got %f", cam.shakeRot)
		}

		// Advance past remaining 0.15s.
		sys.Update(w, 0.16)
		cam = teishoku.GetComponent[CameraComponent](w, camEnt)
		if cam.IsShaking() {
			t.Fatal("expected IsShaking() == false after duration elapsed")
		}
		if cam.shakeOffset != (Vector{}) || cam.shakeRot != 0 {
			t.Fatalf("expected shake offsets reset to zero, got offset=%+v rot=%f", cam.shakeOffset, cam.shakeRot)
		}
		ac := GetActiveCamera(w)
		if ac == nil || ac.Position != V(100, 200) || ac.Rotation != 0.25 {
			t.Fatalf("expected ActiveCamera restored to base pose, got %+v", ac)
		}

		// ShakeWithRotation.
		cam.ShakeWithRotation(0.20, 10.0, 0.3)
		if !cam.IsShaking() {
			t.Fatal("expected IsShaking() == true for ShakeWithRotation")
		}

		sys.Update(w, 0.03)
		cam = teishoku.GetComponent[CameraComponent](w, camEnt)
		if !cam.IsShaking() {
			t.Fatal("expected IsShaking() == true mid-ShakeWithRotation")
		}
		if cam.shakeOffset.IsZero() || cam.shakeRot == 0 {
			t.Fatalf("expected both positional and rotational shake offsets mid-shake, got offset=%+v rot=%f", cam.shakeOffset, cam.shakeRot)
		}

		sys.Update(w, 0.20)
		cam = teishoku.GetComponent[CameraComponent](w, camEnt)
		if cam.IsShaking() {
			t.Fatal("expected ShakeWithRotation to finish")
		}
		if cam.shakeOffset != (Vector{}) || cam.shakeRot != 0 {
			t.Fatalf("expected ShakeWithRotation offsets reset to zero, got offset=%+v rot=%f", cam.shakeOffset, cam.shakeRot)
		}

		// Zero power/duration clears shake immediately.
		cam.ShakeWithRotation(0.5, 10, 0.2)
		cam.ShakeWithRotation(0, 0, 0)
		if cam.IsShaking() {
			t.Fatal("expected zero ShakeWithRotation to clear active shake")
		}
	})
}

func TestCameraBoundsAndCoordinates(t *testing.T) {
	t.Run("BoundsClampingAndSmallWorldCentering", func(t *testing.T) {
		w := teishoku.NewWorld(16)
		sys := NewCameraSystem()
		sys.Initialize(w)

		camInit := NewCameraComponent(800, 600)
		camInit.SetBounds(NewRectangle(0, 0, 2000, 1500))
		camInit.SetPosition(V(-500, -500))
		camEnt := teishoku.NewBuilder[CameraComponent](w).NewEntityWith(*camInit)

		sys.Update(w, 1.0/60.0)
		cam := teishoku.GetComponent[CameraComponent](w, camEnt)
		if !approxEqual(cam.Position.X, 400, 1e-9) || !approxEqual(cam.Position.Y, 300, 1e-9) {
			t.Fatalf("expected min-bound clamp to (400, 300), got %+v", cam.Position)
		}

		cam.SetPosition(V(5000, 5000))
		sys.Update(w, 1.0/60.0)
		cam = teishoku.GetComponent[CameraComponent](w, camEnt)
		if !approxEqual(cam.Position.X, 1600, 1e-9) || !approxEqual(cam.Position.Y, 1200, 1e-9) {
			t.Fatalf("expected max-bound clamp to (1600, 1200), got %+v", cam.Position)
		}

		// Zoom=2 halves visible world area (400x300 -> half 200x150).
		cam.SetZoom(2.0)
		cam.SetPosition(V(-500, -500))
		sys.Update(w, 1.0/60.0)
		cam = teishoku.GetComponent[CameraComponent](w, camEnt)
		if !approxEqual(cam.Position.X, 200, 1e-9) || !approxEqual(cam.Position.Y, 150, 1e-9) {
			t.Fatalf("expected zoomed min-bound clamp to (200, 150), got %+v", cam.Position)
		}

		// World smaller than viewport centers camera along both axes.
		cam.SetZoom(1.0)
		cam.SetBounds(NewRectangle(100, 200, 500, 500)) // 400x300 < 800x600
		cam.Velocity = V(99, -88)
		cam.SetPosition(V(0, 0))
		sys.Update(w, 1.0/60.0)
		cam = teishoku.GetComponent[CameraComponent](w, camEnt)
		if !approxEqual(cam.Position.X, 300, 1e-9) || !approxEqual(cam.Position.Y, 350, 1e-9) {
			t.Fatalf("expected small world centering at (300, 350), got %+v", cam.Position)
		}
	})

	t.Run("WorldScreenRoundTrip_PanZoomRotate", func(t *testing.T) {
		cam := NewCameraComponent(
			800, 600,
			WithCameraPosition(V(123.5, -456.25)),
			WithCameraZoom(2.0),
			WithCameraRotation(0.4),
			WithCameraPixelSnap(false),
		)

		// Camera position must map to exact viewport center.
		centerScreen := cam.WorldToScreen(cam.Position)
		if !approxEqual(centerScreen.X, 400, 1e-9) || !approxEqual(centerScreen.Y, 300, 1e-9) {
			t.Fatalf("expected camera Position to map to screen center (400, 300), got %+v", centerScreen)
		}

		worldSamples := []Vector{
			V(0, 0),
			V(123.5, -456.25),
			V(-312.4, 88.9),
			V(999.1, 42.3),
		}
		for _, wp := range worldSamples {
			sp := cam.WorldToScreen(wp)
			roundTrip := cam.ScreenToWorld(sp)
			if !approxEqual(roundTrip.X, wp.X, 1e-9) || !approxEqual(roundTrip.Y, wp.Y, 1e-9) {
				t.Fatalf("WorldToScreen->ScreenToWorld mismatch for %+v: got %+v", wp, roundTrip)
			}
		}

		screenSamples := []Vector{
			V(0, 0),
			V(800, 0),
			V(800, 600),
			V(0, 600),
			V(250.75, 410.25),
		}
		for _, sp := range screenSamples {
			wp := cam.ScreenToWorld(sp)
			roundTrip := cam.WorldToScreen(wp)
			if !approxEqual(roundTrip.X, sp.X, 1e-9) || !approxEqual(roundTrip.Y, sp.Y, 1e-9) {
				t.Fatalf("ScreenToWorld->WorldToScreen mismatch for %+v: got %+v", sp, roundTrip)
			}
		}
	})

	t.Run("ViewBounds_Visibility_PixelSnap_ActiveCameraSync", func(t *testing.T) {
		w := teishoku.NewWorld(16)
		if got := GetActiveCamera(w); got != nil {
			t.Fatalf("expected GetActiveCamera == nil before update, got %+v", got)
		}
		if got := GetActiveCamera(nil); got != nil {
			t.Fatalf("expected GetActiveCamera(nil) == nil, got %+v", got)
		}

		sys := NewCameraSystem()
		sys.Initialize(w)

		camInit := NewCameraComponent(
			800, 600,
			WithCameraPosition(V(100, 50)),
			WithCameraZoom(2.0),
		)
		camEnt := teishoku.NewBuilder[CameraComponent](w).NewEntityWith(*camInit)
		sys.Update(w, 1.0/60.0)

		cam := teishoku.GetComponent[CameraComponent](w, camEnt)
		vb := cam.ViewBounds()
		// Viewport 800x600 at zoom 2 -> 400x300 around (100, 50): [-100, -100] .. [300, 200]
		if !approxEqual(vb.Min.X, -100, 1e-9) || !approxEqual(vb.Min.Y, -100, 1e-9) ||
			!approxEqual(vb.Max.X, 300, 1e-9) || !approxEqual(vb.Max.Y, 200, 1e-9) {
			t.Fatalf("unexpected unrotated ViewBounds: %+v", vb)
		}

		if !cam.IsVisible(NewRectangle(50, 0, 150, 100)) {
			t.Fatal("expected inside rect to be visible")
		}
		if cam.IsVisible(NewRectangle(400, 400, 500, 500)) {
			t.Fatal("expected far outside rect not to be visible")
		}
		if !cam.IsPointVisible(V(100, 50), 0) {
			t.Fatal("expected center point to be visible")
		}
		if cam.IsPointVisible(V(310, 50), 0) {
			t.Fatal("expected point outside ViewBounds with margin=0 not to be visible")
		}
		if !cam.IsPointVisible(V(310, 50), 15) {
			t.Fatal("expected point within margin=15 of ViewBounds to be visible")
		}

		// Rotated ViewBounds encloses all 4 screen corners mapped to world space.
		cam.SetRotation(0.4)
		rotVB := cam.ViewBounds()
		corners := []Vector{V(0, 0), V(800, 0), V(800, 600), V(0, 600)}
		for _, c := range corners {
			wc := cam.ScreenToWorld(c)
			if wc.X < rotVB.Min.X-1e-9 || wc.X > rotVB.Max.X+1e-9 ||
				wc.Y < rotVB.Min.Y-1e-9 || wc.Y > rotVB.Max.Y+1e-9 {
				t.Fatalf("rotated corner %+v outside ViewBounds %+v", wc, rotVB)
			}
		}

		// PixelSnap is enabled by default and snaps final view matrix translation components
		// to integer pixels when unrotated.
		snapCam := NewCameraComponent(
			801, 601,
			WithCameraPosition(V(100.37, 200.68)),
		)
		if !snapCam.PixelSnap {
			t.Fatal("expected PixelSnap to default to true")
		}
		vm := snapCam.ViewMatrix()
		tx := vm.Element(0, 2)
		ty := vm.Element(1, 2)
		if tx != math.Round(tx) || ty != math.Round(ty) {
			t.Fatalf("expected PixelSnap integer translation, got tx=%f ty=%f", tx, ty)
		}

		// When camera rotation is non-zero, PixelSnap leaves translation unrounded.
		snapCam.SetRotation(0.25)
		rotVM := snapCam.ViewMatrix()
		rotCamFree := NewCameraComponent(
			801, 601,
			WithCameraPosition(V(100.37, 200.68)),
			WithCameraRotation(0.25),
			WithCameraPixelSnap(false),
		)
		if rotVM != rotCamFree.ViewMatrix() {
			t.Fatalf("expected PixelSnap to skip rounding when Rotation != 0")
		}

		// ActiveCamera resource syncs and delegates WorldToScreen/ScreenToWorld/IsVisible/IsPointVisible.
		sys.Update(w, 1.0/60.0)
		cam = teishoku.GetComponent[CameraComponent](w, camEnt)
		ac := GetActiveCamera(w)
		if ac == nil || !ac.HasCamera {
			t.Fatalf("expected valid GetActiveCamera after Update, got %+v", ac)
		}
		if ac.Position != cam.Position || ac.Zoom != cam.Zoom || ac.Rotation != cam.Rotation {
			t.Fatalf("ActiveCamera state mismatch: got %+v want pos=%+v zoom=%f rot=%f", ac, cam.Position, cam.Zoom, cam.Rotation)
		}
		pt := V(140, 80)
		if !ac.WorldToScreen(pt).Equals(cam.WorldToScreen(pt)) {
			t.Fatalf("ActiveCamera.WorldToScreen mismatch")
		}
		if !ac.ScreenToWorld(V(200, 150)).Equals(cam.ScreenToWorld(V(200, 150))) {
			t.Fatalf("ActiveCamera.ScreenToWorld mismatch")
		}
		if !ac.IsVisible(NewRectangle(90, 40, 110, 60)) || ac.IsVisible(NewRectangle(900, 900, 950, 950)) {
			t.Fatal("ActiveCamera.IsVisible mismatch")
		}
		if !ac.IsPointVisible(V(100, 50), 0) {
			t.Fatal("ActiveCamera.IsPointVisible mismatch")
		}

		// Deactivating the only camera makes GetActiveCamera(w) return nil.
		cam.Active = false
		sys.Update(w, 1.0/60.0)
		if got := GetActiveCamera(w); got != nil {
			t.Fatalf("expected GetActiveCamera(w) == nil after deactivation, got %+v", got)
		}
	})
}

func TestCameraPixelSnapZeroRelativeJitter(t *testing.T) {
	assertZeroRelativeJitter := func(t *testing.T, frame int, cam *CameraComponent) {
		t.Helper()
		vm := cam.ViewMatrix()
		s1x, s1y := vm.Apply(320, 240)
		s2x, s2y := vm.Apply(352, 240)

		if s1x != math.Trunc(s1x) || s1y != math.Trunc(s1y) ||
			s2x != math.Trunc(s2x) || s2y != math.Trunc(s2y) {
			t.Fatalf("frame %d (pos=%+v): expected exact integer screen coords, got p1=(%.17g, %.17g) p2=(%.17g, %.17g)",
				frame, cam.Position, s1x, s1y, s2x, s2y)
		}
		if sepX, sepY := s2x-s1x, s2y-s1y; sepX != 32.0 || sepY != 0.0 {
			t.Fatalf("frame %d (pos=%+v): expected exact 32.0 separation, got (%.17g, %.17g)",
				frame, cam.Position, sepX, sepY)
		}

		// Verify InvViewMatrix stays consistent with the snapped ViewMatrix.
		w1 := cam.ScreenToWorld(V(s1x, s1y))
		w2 := cam.ScreenToWorld(V(s2x, s2y))
		if !approxEqual(w1.X, 320, 1e-9) || !approxEqual(w1.Y, 240, 1e-9) ||
			!approxEqual(w2.X, 352, 1e-9) || !approxEqual(w2.Y, 240, 1e-9) {
			t.Fatalf("frame %d: InvViewMatrix round-trip mismatch: w1=%+v w2=%+v", frame, w1, w2)
		}
	}

	t.Run("SmoothFollow60FramesOddViewport", func(t *testing.T) {
		w := teishoku.NewWorld(16)
		sys := NewCameraSystem()
		sys.Initialize(w)

		target := teishoku.NewBuilder[TransformComponent](w).NewEntityWith(TransformComponent{
			Position: Point{X: 250.73, Y: 210.61},
			Scale:    Point{X: 1, Y: 1},
		})

		camInit := NewCameraComponent(
			801, 601,
			WithCameraPosition(V(100.13, 150.29)),
			WithCameraFollowMode(CameraFollowSmooth),
			WithCameraFollowSpeed(5.0),
		)
		camInit.FollowEntity(target, Vector{})
		camEnt := teishoku.NewBuilder[CameraComponent](w).NewEntityWith(*camInit)

		for frame := range 60 {
			sys.Update(w, 1.0/60.0)
			cam := teishoku.GetComponent[CameraComponent](w, camEnt)
			assertZeroRelativeJitter(t, frame, cam)
		}
	})

	t.Run("ExplicitFractionalPositions60Frames", func(t *testing.T) {
		cam := NewCameraComponent(800, 600, WithCameraPosition(V(100.13, 200.07)))
		fracSteps := []float64{0.34, 0.42, 0.27, 0.19, 0.31}
		pos := cam.Position
		for frame := range 60 {
			cam.SetPosition(pos)
			assertZeroRelativeJitter(t, frame, cam)
			pos.X += fracSteps[frame%len(fracSteps)]
			pos.Y += fracSteps[(frame+2)%len(fracSteps)]
		}
	})
}

func TestShadowVertexBuildersAndLight(t *testing.T) {
	t.Run("ProjectedShadowVertices", func(t *testing.T) {
		var verts [4]ebiten.Vertex
		tr := TransformComponent{
			Position: Point{X: 100, Y: 200},
			Scale:    Point{X: 1, Y: 1},
			Offset:   Point{X: 16, Y: 32},
		}
		sp := NewSpriteComponent(0, 32, 32)
		sh := NewProjectedShadow(0.5, 0.75)
		sh.FadeOut = true
		sh.FadeAlpha = 0.25
		sh.Opacity = 0.8

		buildProjectedShadowVertices(
			&verts, &tr, &sp, &sh,
			sh.Angle, sh.Length,
			0, 0, 32, 32,
			color.RGBA{R: 10, G: 20, B: 40, A: 255},
			sh.Opacity, false,
		)

		// Base anchored at bottom (y=200), x in [84, 116].
		if !approxEqual32(verts[0].DstX, 84, 1e-5) || !approxEqual32(verts[0].DstY, 200, 1e-5) ||
			!approxEqual32(verts[1].DstX, 116, 1e-5) || !approxEqual32(verts[1].DstY, 200, 1e-5) {
			t.Fatalf("unexpected projected shadow base vertices: v0=%+v v1=%+v", verts[0], verts[1])
		}

		// Top skewed by Angle (32 * 0.5 = 16) and Length (32 * 0.75 = 24).
		if !approxEqual32(verts[3].DstX, 100, 1e-5) || !approxEqual32(verts[3].DstY, 224, 1e-5) ||
			!approxEqual32(verts[2].DstX, 132, 1e-5) || !approxEqual32(verts[2].DstY, 224, 1e-5) {
			t.Fatalf("unexpected projected shadow tip vertices: v2=%+v v3=%+v", verts[2], verts[3])
		}

		// FadeOut sets tip alpha to baseAlpha * FadeAlpha (0.8 * 0.25 = 0.2).
		if !approxEqual32(verts[0].ColorA, 0.8, 1e-5) || !approxEqual32(verts[2].ColorA, 0.2, 1e-5) {
			t.Fatalf("expected base alpha 0.8 and tip alpha 0.2, got base=%f tip=%f", verts[0].ColorA, verts[2].ColorA)
		}

		// PreserveColor preserves sprite RGB by using premultiplied white (a, a, a, a).
		refl := NewReflectionShadow(1.0)
		refl.FadeOut = false
		buildProjectedShadowVertices(
			&verts, &tr, &sp, &refl,
			refl.Angle, refl.Length,
			0, 0, 32, 32,
			color.RGBA{R: 0, G: 0, B: 0, A: 255},
			0.5, false,
		)
		if !approxEqual32(verts[0].ColorR, 0.5, 1e-5) || !approxEqual32(verts[0].ColorG, 0.5, 1e-5) ||
			!approxEqual32(verts[0].ColorB, 0.5, 1e-5) || !approxEqual32(verts[0].ColorA, 0.5, 1e-5) {
			t.Fatalf("expected PreserveColor premultiplied (0.5,0.5,0.5,0.5), got %+v", verts[0])
		}

		// Negative Scale.X flips UV horizontally without inverting vertex DstX order.
		trFlip := tr
		trFlip.Scale.X = -1
		buildProjectedShadowVertices(
			&verts, &trFlip, &sp, &sh,
			sh.Angle, sh.Length,
			0, 0, 32, 32,
			sh.Color, sh.Opacity, false,
		)
		if verts[0].DstX >= verts[1].DstX {
			t.Fatalf("expected non-inverted DstX order under negative Scale.X, got v0=%f v1=%f", verts[0].DstX, verts[1].DstX)
		}
		if verts[0].SrcX != 32 || verts[1].SrcX != 0 {
			t.Fatalf("expected flipped SrcX (32 -> 0), got v0=%f v1=%f", verts[0].SrcX, verts[1].SrcX)
		}

		// Elevation shifts base by (Elevation*angle, Elevation*0.5).
		shElev := sh
		shElev.Elevation = 20
		buildProjectedShadowVertices(
			&verts, &tr, &sp, &shElev,
			0.5, shElev.Length,
			0, 0, 32, 32,
			shElev.Color, shElev.Opacity, false,
		)
		if !approxEqual32(verts[0].DstX, 94, 1e-5) || !approxEqual32(verts[0].DstY, 210, 1e-5) {
			t.Fatalf("expected elevation base shift (+10, +10) -> (94, 210), got (%f, %f)", verts[0].DstX, verts[0].DstY)
		}

		// Non-square / bottom-trimmed sprite with sh.Scale.Y < 1 preserves exact sun ray ratio skewX/projY == angle/length
		// and grounds base at ly == 0 when Offset.Y == Height - BottomTrim.
		spTrim := NewSpriteComponent(0, 112, 112)
		trTrim := TransformComponent{
			Position: Point{X: 200, Y: 300},
			Scale:    Point{X: 0.5, Y: 0.5},
			Offset:   Point{X: 56, Y: 104},
		}
		shTrim := NewProjectedShadow(0.55, -0.68, WithShadowBottomTrim(8))
		shTrim.Scale = V(1.0, 0.76)
		frame := resolveProjectedShadowFrame(&trTrim, &spTrim, &shTrim, 0, 0, 112, 112)
		if !approxEqual(frame.ly, 0, 1e-9) {
			t.Fatalf("expected grounded local base ly=0 with BottomTrim=8 and Offset.Y=104, got %f", frame.ly)
		}
		buildProjectedShadowVerticesOffset(
			&verts, &trTrim, &spTrim, &shTrim, Vector{},
			shTrim.Angle, shTrim.Length,
			0, 0, 112, 112,
			shTrim.Color, shTrim.Opacity, false,
		)
		if !approxEqual32(verts[0].DstY, 300, 1e-4) || !approxEqual32(verts[1].DstY, 300, 1e-4) {
			t.Fatalf("expected trimmed projected shadow base Y=300, got v0=%f v1=%f", verts[0].DstY, verts[1].DstY)
		}
		skewX := float64(verts[3].DstX - verts[0].DstX)
		projY := float64(verts[3].DstY - verts[0].DstY)
		wantRatio := shTrim.Angle / shTrim.Length
		if !approxEqual(skewX/projY, wantRatio, 1e-4) {
			t.Fatalf("expected skewX/projY == angle/length (%.6f), got %.6f (skewX=%.4f projY=%.4f)", wantRatio, skewX/projY, skewX, projY)
		}
	})

	t.Run("DropShadowVertices", func(t *testing.T) {
		var verts [4]ebiten.Vertex
		tr := TransformComponent{
			Position: Point{X: 50, Y: 60},
			Scale:    Point{X: 1, Y: 1},
			Rotation: math.Pi / 2.0,
		}
		sp := NewSpriteComponent(0, 20, 10)
		sh := NewDropShadow(V(6, 8))
		sh.Elevation = 10

		buildDropShadowVertices(
			&verts, &tr, &sp, &sh,
			0.4,
			0, 0, 20, 10,
			sh.Color, 0.5, false,
		)

		// tx = 50 + 6 + 10*0.4 = 60, ty = 60 + 8 + 10*0.5 = 73.
		// Rotating (0..20, 0..10) by +pi/2 maps (x, y) -> (-y, x).
		if !approxEqual32(verts[0].DstX, 60, 1e-4) || !approxEqual32(verts[0].DstY, 73, 1e-4) ||
			!approxEqual32(verts[1].DstX, 60, 1e-4) || !approxEqual32(verts[1].DstY, 93, 1e-4) ||
			!approxEqual32(verts[2].DstX, 50, 1e-4) || !approxEqual32(verts[2].DstY, 93, 1e-4) ||
			!approxEqual32(verts[3].DstX, 50, 1e-4) || !approxEqual32(verts[3].DstY, 73, 1e-4) {
			t.Fatalf("unexpected rotated+elevated drop shadow vertices: %+v", verts)
		}
		if !approxEqual32(verts[0].ColorA, 0.5, 1e-5) {
			t.Fatalf("expected drop shadow ColorA=0.5, got %f", verts[0].ColorA)
		}
	})

	t.Run("ContactShadowVertices", func(t *testing.T) {
		var verts [4]ebiten.Vertex
		tr := TransformComponent{
			Position: Point{X: 100, Y: 100},
			Scale:    Point{X: 2, Y: 1},
			Offset:   Point{X: 20, Y: 20},
		}
		sp := NewSpriteComponent(0, 40, 20)
		sh := NewContactShadow(0, 0) // auto radius from sprite

		ok := buildContactShadowVertices(&verts, &tr, &sp, &sh, 0, 0, 64, 64, sh.Color, 0.6)
		if !ok {
			t.Fatal("expected auto-sized contact shadow to return true")
		}

		// rx = 40 * 0.45 * 2 = 36 -> width = 72; ry = 36 * 0.45 = 16.2 -> height = 32.4.
		width0 := verts[1].DstX - verts[0].DstX
		height0 := verts[2].DstY - verts[1].DstY
		alpha0 := verts[0].ColorA
		if !approxEqual32(width0, 72, 1e-4) || !approxEqual32(height0, 32.4, 1e-4) {
			t.Fatalf("expected auto contact dimensions (72, 32.4), got (%f, %f)", width0, height0)
		}

		// Elevation shrinks radius and softens alpha.
		shElev := sh
		shElev.Elevation = 50
		ok = buildContactShadowVertices(&verts, &tr, &sp, &shElev, 0, 0, 64, 64, shElev.Color, 0.6)
		if !ok {
			t.Fatal("expected elevated contact shadow to return true")
		}
		widthElev := verts[1].DstX - verts[0].DstX
		alphaElev := verts[0].ColorA
		if widthElev >= width0 {
			t.Fatalf("expected elevation to shrink radius: base=%f elev=%f", width0, widthElev)
		}
		if alphaElev >= alpha0 {
			t.Fatalf("expected elevation to soften alpha: base=%f elev=%f", alpha0, alphaElev)
		}
		if !approxEqual32(alphaElev, 0.6*0.5, 1e-5) { // 1/(1+50*0.02) = 0.5
			t.Fatalf("expected elevated alpha 0.3, got %f", alphaElev)
		}

		// Zero-area contact shadow returns false.
		zeroSh := NewContactShadow(0, 0)
		if buildContactShadowVertices(&verts, &tr, nil, &zeroSh, 0, 0, 64, 64, zeroSh.Color, 0.6) {
			t.Fatal("expected zero-area contact shadow with nil sprite to return false")
		}
		zeroSp := NewSpriteComponent(0, 0, 0)
		if buildContactShadowVertices(&verts, &tr, &zeroSp, &zeroSh, 0, 0, 64, 64, zeroSh.Color, 0.6) {
			t.Fatal("expected zero-area contact shadow with zero-size sprite to return false")
		}
	})

	t.Run("ContactShadowMaskAndNightOpacity", func(t *testing.T) {
		cases := []struct {
			name            string
			opacity         float64
			globalOpacity   float64
			contactMin      float64
			sunMaskScale    float64
			toMask          bool
			deferredRescale bool
			wantDrawOpacity float64
			wantToMask      bool
		}{
			{
				name:            "DayMaskHonorsAuthoredOpacity",
				opacity:         0.28,
				globalOpacity:   0.76,
				contactMin:      0.24,
				sunMaskScale:    1.0,
				toMask:          true,
				wantDrawOpacity: 0.28 / 0.76,
				wantToMask:      true,
			},
			{
				name:            "NightUsesContactMinWithoutInflatingProp",
				opacity:         0.28,
				globalOpacity:   0.10,
				contactMin:      0.24,
				sunMaskScale:    1.0,
				toMask:          true,
				wantDrawOpacity: 0.24,
				wantToMask:      false,
			},
			{
				name:            "NightNeverInflatesSoftProp",
				opacity:         0.18,
				globalOpacity:   0.10,
				contactMin:      0.24,
				sunMaskScale:    1.0,
				toMask:          true,
				wantDrawOpacity: 0.18,
				wantToMask:      false,
			},
			{
				name:            "DuskStaysMaskedWhenGlobalExceedsNightTarget",
				opacity:         0.18,
				globalOpacity:   0.20,
				contactMin:      0.24,
				sunMaskScale:    1.0,
				toMask:          true,
				wantDrawOpacity: 0.18 / 0.20,
				wantToMask:      true,
			},
			{
				name:            "MaskAlphaClampedToOne",
				opacity:         0.90,
				globalOpacity:   0.50,
				contactMin:      0.24,
				sunMaskScale:    1.0,
				toMask:          true,
				wantDrawOpacity: 1.0,
				wantToMask:      true,
			},
			{
				name:            "ImmediateSunMaskScaleApplied",
				opacity:         0.28,
				globalOpacity:   0.76,
				contactMin:      0.24,
				sunMaskScale:    0.60,
				toMask:          true,
				deferredRescale: false,
				wantDrawOpacity: (0.28 / 0.76) * 0.60,
				wantToMask:      true,
			},
			{
				name:            "DeferredSunRescaleLeavesMaskAlphaUnscaled",
				opacity:         0.28,
				globalOpacity:   0.76,
				contactMin:      0.24,
				sunMaskScale:    0.60,
				toMask:          true,
				deferredRescale: true,
				wantDrawOpacity: 0.28 / 0.76,
				wantToMask:      true,
			},
			{
				name:            "DirectModePassesOpacityUnchanged",
				opacity:         0.28,
				globalOpacity:   0.76,
				contactMin:      0.24,
				sunMaskScale:    0.50,
				toMask:          false,
				wantDrawOpacity: 0.28,
				wantToMask:      false,
			},
			{
				name:            "ZeroContactMinStaysMaskedAtNight",
				opacity:         0.28,
				globalOpacity:   0.10,
				contactMin:      0.0,
				sunMaskScale:    1.0,
				toMask:          true,
				wantDrawOpacity: 1.0,
				wantToMask:      true,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				gotOpacity, gotToMask := resolveContactShadowMode(
					tc.opacity, tc.globalOpacity, tc.contactMin, tc.sunMaskScale,
					tc.toMask, tc.deferredRescale,
				)
				if gotToMask != tc.wantToMask {
					t.Fatalf("toMask: got %v, want %v", gotToMask, tc.wantToMask)
				}
				if !approxEqual(gotOpacity, tc.wantDrawOpacity, 1e-6) {
					t.Fatalf("drawOpacity: got %.6f, want %.6f", gotOpacity, tc.wantDrawOpacity)
				}
			})
		}
	})

	t.Run("ShadowRenderSystemOptionsSettersDisposeAndLight", func(t *testing.T) {
		col := color.RGBA{R: 15, G: 25, B: 45, A: 255}
		sys := NewShadowRenderSystem(
			WithShadowComposited(false),
			WithShadowBlur(4.5), // positive blur implicitly enables composited
			WithShadowGlobalOpacity(0.65),
			WithShadowGlobalColor(col),
			WithShadowFrustumMargin(200),
		)

		if !sys.IsComposited() {
			t.Fatal("expected positive WithShadowBlur to enable composited mode")
		}
		if !approxEqual(sys.BlurRadius(), 4.5, 1e-9) {
			t.Fatalf("expected BlurRadius=4.5, got %f", sys.BlurRadius())
		}
		if !approxEqual(sys.globalOpacity, 0.65, 1e-9) {
			t.Fatalf("expected globalOpacity=0.65, got %f", sys.globalOpacity)
		}
		if !sys.hasGlobalColor || sys.globalColor != col {
			t.Fatalf("expected globalColor=%+v, got has=%v col=%+v", col, sys.hasGlobalColor, sys.globalColor)
		}
		if !approxEqual(sys.frustumMargin, 200, 1e-9) {
			t.Fatalf("expected frustumMargin=200, got %f", sys.frustumMargin)
		}

		// Negative clamping and runtime setters.
		sys.SetComposited(false)
		if sys.IsComposited() {
			t.Fatal("expected SetComposited(false) to disable composited mode")
		}
		sys.SetBlurRadius(2.5)
		if !sys.IsComposited() || !approxEqual(sys.BlurRadius(), 2.5, 1e-9) {
			t.Fatalf("expected SetBlurRadius(2.5) to enable composited mode and set radius=2.5")
		}
		sys.SetBlurRadius(-3.0)
		if sys.BlurRadius() != 0 {
			t.Fatalf("expected negative SetBlurRadius to clamp to 0, got %f", sys.BlurRadius())
		}
		sys.SetGlobalOpacity(1.5)
		if sys.globalOpacity != 1.0 {
			t.Fatalf("expected opacity clamp to 1.0, got %f", sys.globalOpacity)
		}
		sys.SetGlobalOpacity(-0.2)
		if sys.globalOpacity != 0.0 {
			t.Fatalf("expected opacity clamp to 0.0, got %f", sys.globalOpacity)
		}

		// Dispose idempotency (with and without allocated offscreen targets).
		sys.Dispose()
		sys.Dispose()
		sys.ensureTargets(64, 64, true)
		if sys.shadowTarget == nil || sys.blurTarget == nil {
			t.Fatal("expected ensureTargets to allocate shadowTarget and blurTarget")
		}
		sys.Dispose()
		sys.Dispose()
		if sys.shadowTarget != nil || sys.blurTarget != nil {
			t.Fatal("expected Dispose to clear shadowTarget and blurTarget")
		}

		// Global ShadowLightComponent constructor & world initialization guard.
		light := NewShadowLightComponent(0.35, 1.25, 0.55, WithShadowLightOffset(V(2, -4)))
		if !light.Enabled || light.Angle != 0.35 || light.Length != 1.25 || light.Opacity != 0.55 || light.Offset != V(2, -4) {
			t.Fatalf("unexpected ShadowLightComponent: %+v", light)
		}

		// Global shadow offset option & runtime getter/setter.
		sysOff := NewShadowRenderSystem(WithShadowGlobalOffset(V(3, -5)))
		if sysOff.GlobalOffset() != V(3, -5) {
			t.Fatalf("expected GlobalOffset=(3,-5), got %+v", sysOff.GlobalOffset())
		}
		sysOff.SetGlobalOffset(V(-1, -6))
		if sysOff.GlobalOffset() != V(-1, -6) {
			t.Fatalf("expected updated GlobalOffset=(-1,-6), got %+v", sysOff.GlobalOffset())
		}

		// Verify extraOffset shifts Projected, Drop, and Contact shadow anchors cleanly.
		var vProj, vDrop, vCont [4]ebiten.Vertex
		trOff := TransformComponent{
			Position: Point{X: 100, Y: 200},
			Scale:    Point{X: 1, Y: 1},
			Offset:   Point{X: 16, Y: 32},
		}
		spOff := NewSpriteComponent(0, 32, 32)
		extra := V(5, -7)

		shProj := NewProjectedShadow(0.25, -0.5)
		shProj.Offset = V(2, -3)
		buildProjectedShadowVerticesOffset(&vProj, &trOff, &spOff, &shProj, extra, shProj.Angle, shProj.Length, 0, 0, 32, 32, shProj.Color, shProj.Opacity, false)
		// Base shifted by sh.Offset + extra = (7, -10) -> X in [91, 123], Y = 190; tip Y = 190 - 16 = 174.
		if !approxEqual32(vProj[0].DstX, 91, 1e-4) || !approxEqual32(vProj[0].DstY, 190, 1e-4) || !approxEqual32(vProj[3].DstY, 174, 1e-4) {
			t.Fatalf("unexpected projected shadow vertices with extraOffset: %+v", vProj)
		}

		shDrop := NewDropShadow(V(2, -3))
		buildDropShadowVerticesOffset(&vDrop, &trOff, &spOff, &shDrop, extra, 0, 0, 0, 32, 32, shDrop.Color, shDrop.Opacity, false)
		// Top-left shifted by (7, -10) from (84, 168) -> (91, 158).
		if !approxEqual32(vDrop[0].DstX, 91, 1e-4) || !approxEqual32(vDrop[0].DstY, 158, 1e-4) {
			t.Fatalf("unexpected drop shadow vertices with extraOffset: %+v", vDrop)
		}

		shCont := NewContactShadow(10, 5)
		shCont.Offset = V(2, -3)
		if !buildContactShadowVerticesOffset(&vCont, &trOff, &spOff, &shCont, extra, 0, 0, 64, 64, shCont.Color, shCont.Opacity) {
			t.Fatal("expected contact shadow with extraOffset to succeed")
		}
		// Center shifted by (7, -10) from (100, 200) -> (107, 190) -> X in [97, 117], Y in [185, 195].
		if !approxEqual32(vCont[0].DstX, 97, 1e-4) || !approxEqual32(vCont[0].DstY, 185, 1e-4) {
			t.Fatalf("unexpected contact shadow vertices with extraOffset: %+v", vCont)
		}

		w := teishoku.NewWorld(16)
		sys.Initialize(w)
		sys.Initialize(w)
	})

	t.Run("ShadowBlurShaderCompiles", func(t *testing.T) {
		shader := getShadowBlurShader()
		if shader == nil {
			t.Fatal("expected getShadowBlurShader() to return a non-nil compiled shader")
		}
	})
}

var (
	benchVertexSink ebiten.Vertex
	benchBoolSink   bool
)

func BenchmarkCameraSystemUpdate(b *testing.B) {
	w := teishoku.NewWorld(16)
	target := teishoku.NewBuilder[TransformComponent](w).NewEntityWith(TransformComponent{
		Position: Point{X: 600, Y: 450},
		Scale:    Point{X: 1, Y: 1},
	})

	camInit := NewCameraComponent(
		800, 600,
		WithCameraPosition(V(500, 400)),
		WithCameraBounds(NewRectangle(0, 0, 2000, 2000)),
		WithCameraFollowMode(CameraFollowSmooth),
	)
	camInit.FollowEntity(target, V(10, 15))
	camInit.ShakeWithRotation(1e9, 6.0, 0.05)
	camInit.Bump(V(4, -3))
	camInit.BumpZoom(0.05)

	camBuilder := teishoku.NewBuilder[CameraComponent](w)
	camEnt := camBuilder.NewEntityWith(*camInit)

	sys := NewCameraSystem()
	sys.Initialize(w)
	sys.Update(w, 1.0/60.0) // warm up

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if cam := camBuilder.Get(camEnt); cam != nil {
			cam.BumpOffset = V(4, -3)
			cam.BumpZoomValue = 0.05
		}
		sys.Update(w, 1.0/60.0)
	}
}

func BenchmarkBuildProjectedShadowVertices1K(b *testing.B) {
	const count = 1000
	transforms := make([]TransformComponent, count)
	sprites := make([]SpriteComponent, count)
	shadows := make([]ShadowComponent, count)
	for i := range count {
		transforms[i] = TransformComponent{
			Position: Point{X: float64(i * 10), Y: float64(i * 5)},
			Scale:    Point{X: 1, Y: 1},
			Offset:   Point{X: 16, Y: 32},
		}
		sprites[i] = NewSpriteComponent(0, 32, 32)
		shadows[i] = NewProjectedShadow(0.4, 0.8)
	}

	var dst [4]ebiten.Vertex
	col := color.RGBA{R: 0, G: 0, B: 0, A: 255}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for i := range count {
			buildProjectedShadowVertices(
				&dst, &transforms[i], &sprites[i], &shadows[i],
				0.4, 0.8,
				0, 0, 32, 32,
				col, 0.4, false,
			)
		}
		benchVertexSink = dst[0]
	}
}

func BenchmarkBuildContactShadowVertices1K(b *testing.B) {
	const count = 1000
	transforms := make([]TransformComponent, count)
	sprites := make([]SpriteComponent, count)
	shadows := make([]ShadowComponent, count)
	for i := range count {
		transforms[i] = TransformComponent{
			Position: Point{X: float64(i * 10), Y: float64(i * 5)},
			Scale:    Point{X: 1, Y: 1},
			Offset:   Point{X: 16, Y: 32},
		}
		sprites[i] = NewSpriteComponent(0, 32, 32)
		shadows[i] = NewContactShadow(0, 0)
		shadows[i].Elevation = float64(i % 20)
	}

	var dst [4]ebiten.Vertex
	col := color.RGBA{R: 0, G: 0, B: 0, A: 255}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for i := range count {
			benchBoolSink = buildContactShadowVertices(
				&dst, &transforms[i], &sprites[i], &shadows[i],
				0, 0, 64, 64,
				col, 0.45,
			)
		}
		benchVertexSink = dst[0]
	}
}

func TestComputeRadialShadowProjection(t *testing.T) {
	light := RadialShadowLight{
		Pos:      V(100, 100),
		Radius:   200,
		Strength: 0.8,
	}

	// Reject too-close and out-of-range objects.
	if _, _, _, ok := ComputeRadialShadowProjection(V(101, 100), light, 0.8); ok {
		t.Fatal("expected object within dist < 2.0 to be rejected")
	}
	if _, _, _, ok := ComputeRadialShadowProjection(V(300, 100), light, 0.8); ok {
		t.Fatal("expected object at dist >= Radius to be rejected")
	}
	if _, _, _, ok := ComputeRadialShadowProjection(V(350, 100), light, 0.8); ok {
		t.Fatal("expected object outside Radius to be rejected")
	}

	// Verify all 4 cardinal and 4 diagonal projection directions away from light.Pos.
	dirs := []struct {
		name        string
		pos         Vector
		expectAngle int // -1 (<0), 0 (~0), +1 (>0)
		expectLen   int // -1 (<0), 0 (~0), +1 (>0)
	}{
		{"North", V(100, 40), 0, -1},
		{"South", V(100, 160), 0, +1},
		{"East", V(160, 100), +1, 0},
		{"West", V(40, 100), -1, 0},
		{"NorthEast", V(140, 60), +1, -1},
		{"NorthWest", V(60, 60), -1, -1},
		{"SouthEast", V(140, 140), +1, +1},
		{"SouthWest", V(60, 140), -1, +1},
	}
	for _, tc := range dirs {
		ang, length, str, ok := ComputeRadialShadowProjection(tc.pos, light, 0.8)
		if !ok || str <= 0 {
			t.Fatalf("%s: expected ok=true and strength>0, got ok=%v str=%f", tc.name, ok, str)
		}
		switch tc.expectAngle {
		case 0:
			if !approxEqual(ang, 0, 1e-6) {
				t.Fatalf("%s: expected angle~0, got %f", tc.name, ang)
			}
		case 1:
			if ang <= 0 {
				t.Fatalf("%s: expected angle>0 (+X skew), got %f", tc.name, ang)
			}
		case -1:
			if ang >= 0 {
				t.Fatalf("%s: expected angle<0 (-X skew), got %f", tc.name, ang)
			}
		}
		switch tc.expectLen {
		case 0:
			if !approxEqual(length, 0, 1e-6) {
				t.Fatalf("%s: expected length~0, got %f", tc.name, length)
			}
		case 1:
			if length <= 0 {
				t.Fatalf("%s: expected length>0 (+Y downward), got %f", tc.name, length)
			}
		case -1:
			if length >= 0 {
				t.Fatalf("%s: expected length<0 (-Y upward), got %f", tc.name, length)
			}
		}
	}

	// Attenuates smoothly toward 0 near Radius.
	_, _, nearStr, okNear := ComputeRadialShadowProjection(V(130, 100), light, 0.8)
	_, _, edgeStr, okEdge := ComputeRadialShadowProjection(V(288, 100), light, 0.8)
	if !okNear || !okEdge || edgeStr >= 0.01 || edgeStr >= nearStr {
		t.Fatalf("expected smooth falloff toward 0 near Radius: near=(%v, %f) edge=(%v, %f)",
			okNear, nearStr, okEdge, edgeStr)
	}
	if _, _, tipStr, okTip := ComputeRadialShadowProjection(V(299, 100), light, 0.8); okTip || tipStr != 0 {
		t.Fatalf("expected cutoff at extreme radius edge to yield ok=false, str=0; got ok=%v str=%f", okTip, tipStr)
	}

	// Spotlight cone culling & soft cone-edge fade.
	spot := RadialShadowLight{
		Pos:         V(100, 100),
		Radius:      200,
		Strength:    0.8,
		IsSpot:      true,
		SpotDir:     V(1, 0),
		CosHalfCone: math.Cos(math.Pi / 6.0), // 30° half-cone
	}
	_, _, centerStr, okCenter := ComputeRadialShadowProjection(V(180, 100), spot, 0.8)
	if !okCenter || centerStr <= 0 {
		t.Fatal("expected object along SpotDir to pass cone check")
	}
	if _, _, _, ok := ComputeRadialShadowProjection(V(20, 100), spot, 0.8); ok {
		t.Fatal("expected object behind spotlight to be culled")
	}
	if _, _, _, ok := ComputeRadialShadowProjection(V(100, 180), spot, 0.8); ok {
		t.Fatal("expected object outside 30deg half-cone to be culled")
	}
	edgeAng := 28.0 * math.Pi / 180.0
	_, _, coneEdgeStr, okConeEdge := ComputeRadialShadowProjection(
		V(100+80*math.Cos(edgeAng), 100+80*math.Sin(edgeAng)), spot, 0.8,
	)
	if !okConeEdge || coneEdgeStr >= centerStr {
		t.Fatalf("expected soft cone-edge fade (< centerStr=%f), got ok=%v str=%f", centerStr, okConeEdge, coneEdgeStr)
	}

	// Radial vertex builder produces valid non-zero area quads with a fixed horizontal base
	// in all 8 directions (4 cardinal + 4 diagonal), aligned radial skew, and distance-driven length.
	tr := TransformComponent{Position: Point{X: 100, Y: 100}, Scale: Point{X: 1, Y: 1}, Offset: Point{X: 16, Y: 32}}
	sp := NewSpriteComponent(0, 32, 48)
	sh := NewProjectedShadow(0, 0.8)
	for _, tc := range dirs {
		ang, length, str, _ := ComputeRadialShadowProjection(tc.pos, light, 0.8)
		var v [4]ebiten.Vertex
		buildRadialProjectedShadowVerticesOffset(&v, &tr, &sp, &sh, Vector{}, ang, length, 0, 0, 32, 48, color.RGBA{A: 255}, str)
		width := float64(v[1].DstX - v[0].DstX)
		if width <= 0 {
			t.Fatalf("%s radial shadow base flipped horizontally: v0=%+v v1=%+v", tc.name, v[0], v[1])
		}
		if baseDY := math.Abs(float64(v[1].DstY - v[0].DstY)); baseDY > 0.35*width {
			t.Fatalf("%s radial shadow base tilted too steeply (|dy|=%.2f > 0.35*%.2f): v0=%+v v1=%+v", tc.name, baseDY, width, v[0], v[1])
		}
		area := math.Abs(float64((v[1].DstX-v[0].DstX)*(v[3].DstY-v[0].DstY) - (v[1].DstY-v[0].DstY)*(v[3].DstX-v[0].DstX)))
		if area <= 50.0 {
			t.Fatalf("%s radial shadow quad collapsed (area=%.2f): %+v", tc.name, area, v)
		}
	}

	// Radial skewX / projY matches angle / length even when ShadowComponent.Scale.Y != 1.0.
	shFlat := NewProjectedShadow(0, 0.8)
	shFlat.Scale = V(1.0, 0.45)
	for _, tc := range dirs[4:] {
		ang, length, str, ok := ComputeRadialShadowProjection(tc.pos, light, 0.8)
		if !ok {
			t.Fatalf("%s: expected ok=true for non-unit Scale.Y check", tc.name)
		}
		var v [4]ebiten.Vertex
		buildRadialProjectedShadowVerticesOffset(&v, &tr, &sp, &shFlat, Vector{}, ang, length, 0, 0, 32, 48, color.RGBA{A: 255}, str)
		skewX := float64(v[3].DstX - v[0].DstX)
		projY := float64(v[3].DstY - v[0].DstY)
		if !approxEqual(skewX/projY, ang/length, 1e-5) {
			t.Fatalf("%s: radial skewX/projY=%.6f != angle/length=%.6f (skewX=%.4f projY=%.4f)", tc.name, skewX/projY, ang/length, skewX, projY)
		}
	}

	// Closer distance produces strictly larger projection magnitude than farther distance.
	nearAng, nearLen, _, okNearDist := ComputeRadialShadowProjection(V(140, 100), light, 0.8)
	farAng, farLen, _, okFarDist := ComputeRadialShadowProjection(V(260, 100), light, 0.8)
	if !okNearDist || !okFarDist {
		t.Fatalf("expected ok=true for distance attenuation check: near=%v far=%v", okNearDist, okFarDist)
	}
	nearMag := math.Hypot(nearAng, nearLen)
	farMag := math.Hypot(farAng, farLen)
	if nearMag <= farMag {
		t.Fatalf("expected closer shadow projection (dist=40, mag=%.4f) > farther (dist=160, mag=%.4f)", nearMag, farMag)
	}
}

func TestShadowRenderSystemRadialLightsAndDrawers(t *testing.T) {
	w := teishoku.NewWorld(64)
	tm := NewTextureManager(WithAtlas(false))
	spriteImg := ebiten.NewImage(32, 48)
	defer spriteImg.Deallocate()
	spriteImg.Fill(color.RGBA{R: 255, G: 255, B: 255, A: 255})
	texID := tm.Add(spriteImg)
	teishoku.AddResource(w.Resources(), tm)

	cam := &ActiveCamera{
		HasCamera:  true,
		Zoom:       1.0,
		ViewBounds: NewRectangle(0, 0, 480, 270),
	}
	teishoku.AddResource(w.Resources(), cam)

	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.Color = color.RGBA{R: 12, G: 16, B: 28, A: 255}
	amb.DaylightFactor = 0.0

	ls := NewLightingSystem(WithLightingSyncAmbient(true))
	ls.Initialize(w)
	defer ls.Dispose()

	// Spawn 4 cardinal casters + 1 ignored entity around a night point light at (240, 135).
	eb := teishoku.NewBuilder3[TransformComponent, SpriteComponent, ShadowComponent](w)
	makeCaster := func(x, y float64) teishoku.Entity {
		return eb.NewEntityWith(
			TransformComponent{Position: Point{X: x, Y: y}, Scale: Point{X: 1, Y: 1}, Offset: Point{X: 16, Y: 44}},
			NewSpriteComponent(texID, 32, 48),
			NewProjectedShadow(0.55, -0.68, WithShadowBottomTrim(4)),
		)
	}
	ignoredPlayer := makeCaster(255, 135)
	cN := makeCaster(240, 80)  // North
	cS := makeCaster(240, 190) // South
	cE := makeCaster(300, 135) // East
	cW := makeCaster(180, 135) // West

	teishoku.NewBuilder2[TransformComponent, Light2DComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 240, Y: 135}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(220, color.RGBA{R: 255, G: 200, B: 120, A: 255},
			WithLightCastShadows(true),
			WithLightIntensity(1.3),
			WithLightIgnoreEntity(ignoredPlayer),
		),
	)

	// Nighttime: Sun globalOpacity is 0.0, yet radial lights + radial drawers must render cleanly.
	shadowSys := NewShadowRenderSystem(
		WithShadowComposited(true),
		WithShadowGlobalOpacity(0.0),
		WithShadowBlur(2.0),
	)
	shadowSys.SetLightingSystem(ls)
	shadowSys.Initialize(w)
	defer shadowSys.Dispose()

	radialCalls := 0
	var gotDst *ebiten.Image
	var gotRL RadialShadowLight
	shadowSys.AddRadialMaskDrawer(func(_ *teishoku.World, dst *ebiten.Image, _ ebiten.GeoM, light RadialShadowLight) {
		radialCalls++
		gotDst = dst
		gotRL = light
	})

	screen := ebiten.NewImage(480, 270)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()
	rdr.Begin(screen)
	shadowSys.Draw(w, rdr)

	if radialCalls != 1 || gotDst == nil || gotDst != shadowSys.shadowTarget {
		t.Fatalf("expected RadialShadowMaskDrawer once with shadowTarget, calls=%d dstMatch=%v", radialCalls, gotDst == shadowSys.shadowTarget)
	}
	if gotRL.Pos != V(240, 135) || gotRL.IgnoreEntity != ignoredPlayer || gotRL.Strength <= 0 {
		t.Fatalf("unexpected RadialShadowLight passed to drawer: %+v", gotRL)
	}
	if shadowSys.shadowTarget == nil || shadowSys.blurTarget == nil {
		t.Fatal("expected nighttime radial shadows with globalOpacity=0 to populate shadowTarget & blurTarget")
	}

	// Zero heap allocations in radial light collection and radial vertex building hot paths.
	if allocs := testing.AllocsPerRun(50, func() {
		_ = shadowSys.collectRadialShadowLights(w, cam)
	}); allocs != 0 {
		t.Fatalf("expected 0 allocations in collectRadialShadowLights, got %.1f", allocs)
	}
	var radialVerts [4]ebiten.Vertex
	radialTr := TransformComponent{Position: Point{X: 240, Y: 80}, Scale: Point{X: 1, Y: 1}, Offset: Point{X: 16, Y: 44}}
	radialSp := NewSpriteComponent(texID, 32, 48)
	radialSh := NewProjectedShadow(0, 0.8)
	if allocs := testing.AllocsPerRun(50, func() {
		ang, length, str, ok := ComputeRadialShadowProjection(V(240, 80), gotRL, 0.8)
		if !ok {
			t.Fatal("expected valid radial projection")
		}
		buildRadialProjectedShadowVerticesOffset(&radialVerts, &radialTr, &radialSp, &radialSh, Vector{}, ang, length, 0, 0, 32, 48, color.RGBA{A: 255}, str)
	}); allocs != 0 {
		t.Fatalf("expected 0 allocations in radial projection + vertex builder, got %.1f", allocs)
	}

	// ClearRadialMaskDrawers removes radial callbacks.
	shadowSys.ClearRadialMaskDrawers()
	prevCalls := radialCalls
	rdr.Begin(screen)
	shadowSys.Draw(w, rdr)
	if radialCalls != prevCalls {
		t.Fatalf("expected 0 radial drawer calls after ClearRadialMaskDrawers, got %d", radialCalls-prevCalls)
	}

	// Verify radial ShadowRenderSystem adds 0 Go heap allocations over Sun-only composited Draw
	// when both perform a single shadowBatch flush (any remaining allocs come from Ebitengine's GPU queue).
	shadowSys.ClearMaskDrawers()
	shadowSys.SetGlobalOpacity(0.45)
	shadowSys.SetLightingSystem(ls)
	allocsRadial := testing.AllocsPerRun(25, func() {
		rdr.Begin(screen)
		shadowSys.Draw(w, rdr)
	})
	shadowSys.SetLightingSystem(nil)
	allocsSunOnly := testing.AllocsPerRun(25, func() {
		rdr.Begin(screen)
		shadowSys.Draw(w, rdr)
	})
	if allocsRadial != allocsSunOnly {
		t.Fatalf("expected 0 extra allocations in radial shadow pass vs Sun-only Draw (radial=%.1f sunOnly=%.1f)",
			allocsRadial, allocsSunOnly)
	}

	// Verify deferred Sun rescale path (globalOpacity > 0 + legacy MaskDrawer + brighter radial light) executes cleanly.
	sunMaskCalls := 0
	shadowSys.SetLightingSystem(ls)
	shadowSys.SetGlobalOpacity(0.15)
	shadowSys.AddMaskDrawer(func(_ *teishoku.World, _ *BatchRenderer, _ *TextureManager, _ *ActiveCamera, _ ShadowLightComponent, _ bool) {
		sunMaskCalls++
	})
	rdr.Begin(screen)
	shadowSys.Draw(w, rdr)
	if sunMaskCalls != 1 {
		t.Fatalf("expected Sun MaskDrawer to execute alongside radial lights when globalOpacity=0.15, got %d", sunMaskCalls)
	}

	// SetLightingSystem(nil) restores Sun-only behavior cleanly.
	shadowSys.SetLightingSystem(nil)
	shadowSys.AddRadialMaskDrawer(func(_ *teishoku.World, _ *ebiten.Image, _ ebiten.GeoM, _ RadialShadowLight) {
		t.Fatal("did not expect RadialShadowMaskDrawer to run when LightingSystem is nil")
	})
	rdr.Begin(screen)
	shadowSys.Draw(w, rdr)
	if sunMaskCalls != 2 || len(shadowSys.radialLightsBuf) != 0 {
		t.Fatalf("expected Sun-only behavior when SetLightingSystem(nil), sunMaskCalls=%d radialBuf=%d",
			sunMaskCalls, len(shadowSys.radialLightsBuf))
	}

	// Verify IgnoreEntity skips radial shadow projection when ignoredPlayer is the sole remaining caster.
	shadowSys.ClearMaskDrawers()
	shadowSys.ClearRadialMaskDrawers()
	shadowSys.SetGlobalOpacity(0.0)
	shadowSys.SetLightingSystem(ls)
	w.RemoveEntity(cN)
	w.RemoveEntity(cS)
	w.RemoveEntity(cE)
	w.RemoveEntity(cW)
	shadowSys.Dispose()
	rdr.Begin(screen)
	shadowSys.Draw(w, rdr)
	if shadowSys.shadowTarget != nil {
		t.Fatal("expected ignoredPlayer entity alone not to begin radial shadow mask pass")
	}
}

func TestSkipRadialProjectedShadow(t *testing.T) {
	w := teishoku.NewWorld(32)
	cam := &ActiveCamera{
		ViewBounds: NewRectangle(0, 0, 480, 270),
		HasCamera:  true,
	}

	lb := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 135}, Scale: Point{X: 1, Y: 1}},
		NewSpotLight2D(320, math.Pi/3.0, color.RGBA{R: 255, G: 248, B: 224, A: 255},
			WithLightCastShadows(true),
			WithLightIntensity(1.35),
			WithLightDaylightVisible(0.62),
			WithLightDaylightShadowStrength(0.38),
			WithLightSkipRadialProjectedShadow(true),
		),
	)
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 280, Y: 135}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(220, color.RGBA{R: 255, G: 200, B: 120, A: 255},
			WithLightCastShadows(true),
			WithLightIntensity(1.3),
		),
	)

	ls := NewLightingSystem(WithLightingSyncAmbient(true))
	ls.Initialize(w)
	defer ls.Dispose()

	collected := ls.CollectFrameShadowLights(w, cam)
	if len(collected) != 2 {
		t.Fatalf("expected CollectFrameShadowLights to retain both lights (analytical shadows), got %d", len(collected))
	}
	if !collected[0].IsSpot || !collected[0].SkipRadialProjectedShadow {
		t.Fatalf("expected spotlight to have SkipRadialProjectedShadow=true, got %+v", collected[0])
	}
	if collected[1].IsSpot || collected[1].SkipRadialProjectedShadow {
		t.Fatalf("expected default point light to have SkipRadialProjectedShadow=false, got %+v", collected[1])
	}

	shadowSys := NewShadowRenderSystem(
		WithShadowComposited(true),
		WithShadowGlobalOpacity(0.0),
	)
	shadowSys.SetLightingSystem(ls)
	shadowSys.Initialize(w)
	defer shadowSys.Dispose()

	maxStr := shadowSys.collectRadialShadowLights(w, cam)
	if maxStr <= 0 {
		t.Fatalf("expected non-zero radial shadow strength from unflagged point light, got %f", maxStr)
	}
	if len(shadowSys.radialLightsBuf) != 1 {
		t.Fatalf("expected exactly 1 radial shadow light (spotlight skipped), got %d: %+v",
			len(shadowSys.radialLightsBuf), shadowSys.radialLightsBuf)
	}
	if shadowSys.radialLightsBuf[0].IsSpot || shadowSys.radialLightsBuf[0].Pos != V(280, 135) {
		t.Fatalf("expected only the default point light at (280, 135) in radialLightsBuf, got %+v",
			shadowSys.radialLightsBuf[0])
	}
}

func TestSkipAnalyticalShadows(t *testing.T) {
	defaultLight := NewPointLight2D(220, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	if defaultLight.SkipAnalyticalShadows {
		t.Fatal("expected SkipAnalyticalShadows to default to false")
	}

	w := teishoku.NewWorld(32)
	cam := &ActiveCamera{
		ViewBounds: NewRectangle(0, 0, 480, 270),
		Zoom:       1.0,
		HasCamera:  true,
	}
	teishoku.AddResource(w.Resources(), cam)
	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.Color = color.RGBA{R: 20, G: 24, B: 36, A: 255}
	amb.DaylightFactor = 0.0
	amb.FlashBoost = 0.85
	teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 240, Y: 135}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(16, WithOccluderOpacity(0.95), WithOccluderSelfShadowPadding(0.0)),
	)
	lb := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	lightEnt := lb.NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 135}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(320, color.RGBA{R: 220, G: 238, B: 255, A: 255},
			WithLightCastShadows(true),
			WithLightIntensity(1.6),
			WithLightDaylightVisible(1.0),
			WithLightDaylightShadowStrength(0.9),
			WithLightSkipAnalyticalShadows(true),
		),
	)
	_, l := lb.Get(lightEnt)
	if !l.SkipAnalyticalShadows {
		t.Fatal("expected WithLightSkipAnalyticalShadows(true) to set SkipAnalyticalShadows=true")
	}

	ls := NewLightingSystem(WithLightingDownsample(0.5), WithLightingSyncAmbient(true))
	ls.Initialize(w)
	defer ls.Dispose()

	var viewM Matrix
	_, _, hasDaySkipped, hasAdditiveSkipped := ls.renderLightmaps(w, screenRect480x270(), cam, viewM, true)
	if hasDaySkipped || hasAdditiveSkipped || ls.daylightShadowBuf != nil ||
		len(ls.shadowInds) != 0 || len(ls.objShadowInds) != 0 || len(ls.dayShadowInds) != 0 ||
		len(ls.frameShadowLights) != 0 {
		t.Fatalf("expected SkipAnalyticalShadows=true to skip analytical carving and additive bloom (hasDay=%v hasAdd=%v dayBuf=%v groundInds=%d objInds=%d dayInds=%d frameLights=%d)",
			hasDaySkipped, hasAdditiveSkipped, ls.daylightShadowBuf != nil, len(ls.shadowInds), len(ls.objShadowInds), len(ls.dayShadowInds), len(ls.frameShadowLights))
	}
	if f := ls.PointLightShadowFactor(w, teishoku.Entity{}, 280, 135); math.Abs(f-1.0) > 1e-6 {
		t.Fatalf("expected PointLightShadowFactor=1.0 behind occluder when SkipAnalyticalShadows=true (post-renderLightmaps), got %.4f", f)
	}
	ls.lightFrameValid = false
	if f := ls.PointLightShadowFactor(w, teishoku.Entity{}, 280, 135); math.Abs(f-1.0) > 1e-6 {
		t.Fatalf("expected PointLightShadowFactor=1.0 behind occluder when SkipAnalyticalShadows=true (collectFrameShadowLights), got %.4f", f)
	}

	cached := ls.CachedShadowLights()
	if len(cached) != 1 || cached[0].Pos != V(200, 135) || cached[0].SkipRadialProjectedShadow {
		t.Fatalf("expected renderLightmaps to publish SkipAnalyticalShadows light to CachedShadowLights, got %+v", cached)
	}
	collected := ls.CollectFrameShadowLights(w, cam)
	if len(collected) != 1 || collected[0].Pos != V(200, 135) || collected[0].SkipRadialProjectedShadow {
		t.Fatalf("expected CollectFrameShadowLights to retain SkipAnalyticalShadows light, got %+v", collected)
	}

	shadowSys := NewShadowRenderSystem(
		WithShadowComposited(true),
		WithShadowGlobalOpacity(0.0),
	)
	shadowSys.SetLightingSystem(ls)
	shadowSys.Initialize(w)
	defer shadowSys.Dispose()

	maxStr := shadowSys.collectRadialShadowLights(w, cam)
	if maxStr <= 0 || len(shadowSys.radialLightsBuf) != 1 || shadowSys.radialLightsBuf[0].Pos != V(200, 135) {
		t.Fatalf("expected ShadowRenderSystem to collect radial shadow light, got maxStr=%f buf=%+v",
			maxStr, shadowSys.radialLightsBuf)
	}

	// Flipping SkipAnalyticalShadows back to false restores analytical occluder carving and additive bloom.
	l.SkipAnalyticalShadows = false
	_, _, hasDayNormal, hasAdditiveNormal := ls.renderLightmaps(w, screenRect480x270(), cam, viewM, true)
	if !hasDayNormal || !hasAdditiveNormal || ls.daylightShadowBuf == nil || len(ls.dayShadowInds) == 0 || len(ls.frameShadowLights) != 1 {
		t.Fatalf("expected SkipAnalyticalShadows=false to carve analytical daylight shadows and enable additive bloom (hasDay=%v hasAdd=%v dayBuf=%v dayInds=%d frameLights=%d)",
			hasDayNormal, hasAdditiveNormal, ls.daylightShadowBuf != nil, len(ls.dayShadowInds), len(ls.frameShadowLights))
	}
	if f := ls.PointLightShadowFactor(w, teishoku.Entity{}, 280, 135); f >= 0.5 {
		t.Fatalf("expected PointLightShadowFactor<0.5 behind occluder when SkipAnalyticalShadows=false, got %.4f", f)
	}
}

func TestRadialShadowBaseTiltClampedForWideSprites(t *testing.T) {
	light := RadialShadowLight{
		Pos:      V(200, 200),
		Radius:   240,
		Strength: 0.9,
	}
	tr := TransformComponent{
		Position: Point{X: 200, Y: 200},
		Scale:    Point{X: 1, Y: 1},
		Offset:   Point{X: 55, Y: 82},
	}
	sp := NewSpriteComponent(0, 110, 82)
	sh := NewProjectedShadow(0, 0.8)

	cases := []struct {
		name string
		pos  Vector
	}{
		{"East", V(260, 200)},
		{"West", V(140, 200)},
	}
	for _, tc := range cases {
		ang, length, str, ok := ComputeRadialShadowProjection(tc.pos, light, 0.8)
		if !ok || str <= 0 {
			t.Fatalf("%s: expected ok=true and str>0, got ok=%v str=%f", tc.name, ok, str)
		}
		var v [4]ebiten.Vertex
		buildRadialProjectedShadowVerticesOffset(&v, &tr, &sp, &sh, Vector{}, ang, length, 0, 0, 110, 82, color.RGBA{A: 255}, str)
		baseDY := math.Abs(float64(v[1].DstY - v[0].DstY))
		if baseDY > 5.25 {
			t.Fatalf("%s wide radial shadow base tilted too far (|v1.Y-v0.Y|=%.3f > 5.25): v0=%+v v1=%+v", tc.name, baseDY, v[0], v[1])
		}
		area := math.Abs(float64((v[1].DstX-v[0].DstX)*(v[3].DstY-v[0].DstY) - (v[1].DstY-v[0].DstY)*(v[3].DstX-v[0].DstX)))
		if area <= 50.0 {
			t.Fatalf("%s wide radial shadow quad collapsed (area=%.2f): %+v", tc.name, area, v)
		}

		var vs [8]ebiten.Vertex
		buildSplitProjectedShadowVerticesOffset(&vs, &tr, &sp, &sh, Vector{}, ang, length, 0, 0, 110, 82, color.RGBA{A: 255}, str, false, true)
		splitDY := math.Abs(float64(vs[3].DstY - vs[0].DstY))
		if splitDY > 5.25 {
			t.Fatalf("%s wide split radial shadow base tilted too far (|v3.Y-v0.Y|=%.3f > 5.25): v0=%+v v3=%+v", tc.name, splitDY, vs[0], vs[3])
		}
	}
}

func TestBuildContactShadowVerticesRotation(t *testing.T) {
	tr := TransformComponent{
		Position: Point{X: 200, Y: 150},
		Scale:    Point{X: 1, Y: 1},
	}
	const rx, ry = 58.0, 34.0
	const cx, cy = 197.0, 127.0 // (200 - 3, 150 - 23)

	sh0 := NewContactShadow(rx, ry)
	sh0.Offset = V(-3, -23)
	sh0.Opacity = 0.60
	if sh0.Rotation != 0 {
		t.Fatalf("expected default Rotation=0, got %v", sh0.Rotation)
	}

	var v0 [4]ebiten.Vertex
	if !buildContactShadowVerticesOffset(&v0, &tr, nil, &sh0, Vector{}, 0, 0, 64, 64, sh0.Color, sh0.Opacity) {
		t.Fatal("expected Rotation=0 contact shadow to return true")
	}
	if !approxEqual32(v0[0].DstX, cx-rx, 1e-4) || !approxEqual32(v0[0].DstY, cy-ry, 1e-4) ||
		!approxEqual32(v0[1].DstX, cx+rx, 1e-4) || !approxEqual32(v0[1].DstY, cy-ry, 1e-4) ||
		!approxEqual32(v0[2].DstX, cx+rx, 1e-4) || !approxEqual32(v0[2].DstY, cy+ry, 1e-4) ||
		!approxEqual32(v0[3].DstX, cx-rx, 1e-4) || !approxEqual32(v0[3].DstY, cy+ry, 1e-4) {
		t.Fatalf("Rotation=0 corners mismatch: %+v", v0)
	}

	sh90 := NewContactShadow(rx, ry, WithShadowRotation(math.Pi/2))
	if !approxEqual(sh90.Rotation, math.Pi/2, 1e-12) {
		t.Fatalf("expected WithShadowRotation to set Rotation=%v, got %v", math.Pi/2, sh90.Rotation)
	}
	sh90.Offset = V(-3, -23)
	var v90 [4]ebiten.Vertex
	if !buildContactShadowVerticesOffset(&v90, &tr, nil, &sh90, Vector{}, 0, 0, 64, 64, sh90.Color, sh90.Opacity) {
		t.Fatal("expected Rotation=Pi/2 contact shadow to return true")
	}
	minX, maxX := v90[0].DstX, v90[0].DstX
	minY, maxY := v90[0].DstY, v90[0].DstY
	for _, v := range v90[1:] {
		if v.DstX < minX {
			minX = v.DstX
		}
		if v.DstX > maxX {
			maxX = v.DstX
		}
		if v.DstY < minY {
			minY = v.DstY
		}
		if v.DstY > maxY {
			maxY = v.DstY
		}
	}
	if !approxEqual32(minX, cx-ry, 1e-4) || !approxEqual32(maxX, cx+ry, 1e-4) ||
		!approxEqual32(minY, cy-rx, 1e-4) || !approxEqual32(maxY, cy+rx, 1e-4) {
		t.Fatalf("expected Rotation=Pi/2 to swap bounds to [%.1f..%.1f]x[%.1f..%.1f], got [%.3f..%.3f]x[%.3f..%.3f]",
			cx-ry, cx+ry, cy-rx, cy+rx, minX, maxX, minY, maxY)
	}

	shTilt := NewContactShadow(rx, ry, WithShadowRotation(-0.45))
	shTilt.Offset = V(-3, -23)
	var vTilt [4]ebiten.Vertex
	if !buildContactShadowVerticesOffset(&vTilt, &tr, nil, &shTilt, Vector{}, 0, 0, 64, 64, shTilt.Color, shTilt.Opacity) {
		t.Fatal("expected tilted contact shadow to return true")
	}
	avgX := float64(vTilt[0].DstX+vTilt[1].DstX+vTilt[2].DstX+vTilt[3].DstX) * 0.25
	avgY := float64(vTilt[0].DstY+vTilt[1].DstY+vTilt[2].DstY+vTilt[3].DstY) * 0.25
	if !approxEqual(avgX, cx, 1e-4) || !approxEqual(avgY, cy, 1e-4) {
		t.Fatalf("expected centroid (%.2f, %.2f), got (%.4f, %.4f)", cx, cy, avgX, avgY)
	}
	e01x := float64(vTilt[1].DstX - vTilt[0].DstX)
	e01y := float64(vTilt[1].DstY - vTilt[0].DstY)
	e03x := float64(vTilt[3].DstX - vTilt[0].DstX)
	e03y := float64(vTilt[3].DstY - vTilt[0].DstY)
	len01 := math.Hypot(e01x, e01y)
	len03 := math.Hypot(e03x, e03y)
	dot := e01x*e03x + e01y*e03y
	if !approxEqual(len01, 2*rx, 1e-3) || !approxEqual(len03, 2*ry, 1e-3) {
		t.Fatalf("expected edge lengths (%.1f, %.1f), got (%.4f, %.4f)", 2*rx, 2*ry, len01, len03)
	}
	if !approxEqual(dot, 0, 1e-3) {
		t.Fatalf("expected orthogonal edges (dot=0), got dot=%.5f", dot)
	}
}

func TestSplitBottomTrimProjectedShadow(t *testing.T) {
	pos := Point{X: 300, Y: 220}
	sp := NewSpriteComponent(0, 112, 112)
	sh := NewProjectedShadow(
		1.8, -0.8,
		WithShadowBottomTrim(8),
		WithShadowSplitBottomTrim(15, 52.0/112.0, 56.0/112.0),
	)
	if !hasSplitBottomTrim(&sh, float64(sp.Height)) {
		t.Fatal("expected hasSplitBottomTrim == true for configured split trim")
	}

	// Unflipped SE: left boot grounded at pos.Y (SrcY=104), right boot lifted 3.5px (SrcY=97).
	trSE := TransformComponent{
		Position: pos,
		Scale:    Point{X: 0.5, Y: 0.5},
		Offset:   Point{X: 56, Y: 104},
	}
	var vertsSE [8]ebiten.Vertex
	buildSplitProjectedShadowVerticesOffset(
		&vertsSE, &trSE, &sp, &sh, Vector{},
		sh.Angle, sh.Length, 0, 0, 112, 112,
		color.RGBA{A: 255}, 0.5, false, false,
	)
	if !approxEqual32(vertsSE[0].DstY, float32(pos.Y), 1e-4) || !approxEqual32(vertsSE[1].DstY, float32(pos.Y), 1e-4) ||
		!approxEqual32(vertsSE[0].SrcY, 104, 1e-4) || !approxEqual32(vertsSE[1].SrcY, 104, 1e-4) {
		t.Fatalf("SE left bottom mismatch: v0=%+v v1=%+v", vertsSE[0], vertsSE[1])
	}
	if !approxEqual32(vertsSE[2].DstY, float32(pos.Y-3.5), 1e-4) || !approxEqual32(vertsSE[3].DstY, float32(pos.Y-3.5), 1e-4) ||
		!approxEqual32(vertsSE[2].SrcY, 97, 1e-4) || !approxEqual32(vertsSE[3].SrcY, 97, 1e-4) {
		t.Fatalf("SE right bottom mismatch: v2=%+v v3=%+v", vertsSE[2], vertsSE[3])
	}
	for i := range 3 {
		if !(vertsSE[i].DstX < vertsSE[i+1].DstX) {
			t.Fatalf("SE bottom DstX not strictly monotonic at %d: %+v >= %+v", i, vertsSE[i].DstX, vertsSE[i+1].DstX)
		}
		if !(vertsSE[4+i].DstX < vertsSE[5+i].DstX) {
			t.Fatalf("SE top DstX not strictly monotonic at %d: %+v >= %+v", i, vertsSE[4+i].DstX, vertsSE[5+i].DstX)
		}
	}

	// Horizontally flipped SW: left-on-screen (back boot) lifted 3.5px (SrcY=97), right-on-screen (front boot) at pos.Y (SrcY=104).
	trSW := TransformComponent{
		Position: pos,
		Scale:    Point{X: -0.5, Y: 0.5},
		Offset:   Point{X: 56, Y: 104},
	}
	var vertsSW [8]ebiten.Vertex
	buildSplitProjectedShadowVerticesOffset(
		&vertsSW, &trSW, &sp, &sh, Vector{},
		sh.Angle, sh.Length, 0, 0, 112, 112,
		color.RGBA{A: 255}, 0.5, false, false,
	)
	if !approxEqual32(vertsSW[0].DstY, float32(pos.Y-3.5), 1e-4) || !approxEqual32(vertsSW[1].DstY, float32(pos.Y-3.5), 1e-4) ||
		!approxEqual32(vertsSW[0].SrcY, 97, 1e-4) || !approxEqual32(vertsSW[1].SrcY, 97, 1e-4) {
		t.Fatalf("SW left-on-screen bottom mismatch: v0=%+v v1=%+v", vertsSW[0], vertsSW[1])
	}
	if !approxEqual32(vertsSW[2].DstY, float32(pos.Y), 1e-4) || !approxEqual32(vertsSW[3].DstY, float32(pos.Y), 1e-4) ||
		!approxEqual32(vertsSW[2].SrcY, 104, 1e-4) || !approxEqual32(vertsSW[3].SrcY, 104, 1e-4) {
		t.Fatalf("SW right-on-screen bottom mismatch: v2=%+v v3=%+v", vertsSW[2], vertsSW[3])
	}
	for i := range 3 {
		if !(vertsSW[i].DstX < vertsSW[i+1].DstX) {
			t.Fatalf("SW bottom DstX not strictly monotonic at %d: %+v >= %+v", i, vertsSW[i].DstX, vertsSW[i+1].DstX)
		}
		if !(vertsSW[4+i].DstX < vertsSW[5+i].DstX) {
			t.Fatalf("SW top DstX not strictly monotonic at %d: %+v >= %+v", i, vertsSW[4+i].DstX, vertsSW[5+i].DstX)
		}
	}

	// Radial split shadow: strictly monotonic X on both rows and grounded split base Y.
	var vertsRadial [8]ebiten.Vertex
	buildSplitProjectedShadowVerticesOffset(
		&vertsRadial, &trSE, &sp, &sh, Vector{},
		1.2, -0.4, 0, 0, 112, 112,
		color.RGBA{A: 255}, 0.6, false, true,
	)
	for i := range 3 {
		if !(vertsRadial[i].DstX < vertsRadial[i+1].DstX) {
			t.Fatalf("radial bottom DstX not strictly monotonic at %d: %+v >= %+v", i, vertsRadial[i].DstX, vertsRadial[i+1].DstX)
		}
		if !(vertsRadial[4+i].DstX < vertsRadial[5+i].DstX) {
			t.Fatalf("radial top DstX not strictly monotonic at %d: %+v >= %+v", i, vertsRadial[4+i].DstX, vertsRadial[5+i].DstX)
		}
	}
	if vertsRadial[2].DstY >= vertsRadial[1].DstY {
		t.Fatalf("expected radial right side lifted above left side: v1.Y=%f v2.Y=%f", vertsRadial[1].DstY, vertsRadial[2].DstY)
	}
	// Right-side SrcY stays anchored at 97 while left-side stays at 104.
	if !approxEqual32(vertsRadial[0].SrcY, 104, 1e-4) || !approxEqual32(vertsRadial[3].SrcY, 97, 1e-4) {
		t.Fatalf("radial SrcY mismatch: v0.SrcY=%f v3.SrcY=%f", vertsRadial[0].SrcY, vertsRadial[3].SrcY)
	}

	// Disabled when SplitBottomTrim <= 0, invalid range, or equal to BottomTrim.
	shZero := NewProjectedShadow(0.5, -0.5, WithShadowBottomTrim(8))
	if hasSplitBottomTrim(&shZero, 112) {
		t.Fatal("expected hasSplitBottomTrim == false when SplitBottomTrim is 0")
	}
	shDisabled := NewProjectedShadow(0.5, -0.5, WithShadowBottomTrim(8), WithShadowSplitBottomTrim(15, 0.6, 0.4))
	if shDisabled.SplitBottomTrim != 0 || hasSplitBottomTrim(&shDisabled, 112) {
		t.Fatalf("expected invalid split bounds to disable SplitBottomTrim, got %+v", shDisabled)
	}
	shEqual := NewProjectedShadow(0.5, -0.5, WithShadowBottomTrim(8), WithShadowSplitBottomTrim(8, 0.4, 0.5))
	if hasSplitBottomTrim(&shEqual, 112) {
		t.Fatal("expected hasSplitBottomTrim == false when SplitBottomTrim equals BottomTrim")
	}

	// Zero heap allocations in buildSplitProjectedShadowVerticesOffset.
	if allocs := testing.AllocsPerRun(50, func() {
		buildSplitProjectedShadowVerticesOffset(
			&vertsSE, &trSE, &sp, &sh, Vector{},
			sh.Angle, sh.Length, 0, 0, 112, 112,
			color.RGBA{A: 255}, 0.5, false, false,
		)
	}); allocs != 0 {
		t.Fatalf("expected 0 allocations in buildSplitProjectedShadowVerticesOffset, got %.1f", allocs)
	}
}
