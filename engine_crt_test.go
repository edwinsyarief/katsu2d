package katsu2d

import (
	"image"
	"math"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
)

func TestEngineFullScreenAPI(t *testing.T) {
	var nilEng *Engine
	if nilEng.IsFullScreen() {
		t.Fatal("expected nil engine IsFullScreen() to be false")
	}
	nilEng.SetFullScreen(true) // must not panic

	e := newTestEngine()
	if e.IsFullScreen() {
		t.Fatal("expected default IsFullScreen() to be false")
	}

	WithFullScreen(true)(e)
	if !e.IsFullScreen() {
		t.Fatal("expected WithFullScreen(true) to enable fullscreen state")
	}

	// Safe before Run() (e.running == false must not call ebiten.SetFullscreen).
	e.SetFullScreen(false)
	if e.IsFullScreen() {
		t.Fatal("expected SetFullScreen(false) to clear fullscreen state")
	}
	e.SetFullScreen(true)
	if !e.IsFullScreen() {
		t.Fatal("expected SetFullScreen(true) to set fullscreen state")
	}
}

func TestEngineCRTLottesAPI(t *testing.T) {
	var nilEng *Engine
	if nilEng.CRTLottesEnabled() {
		t.Fatal("expected nil engine CRTLottesEnabled() to be false")
	}
	if w, h := nilEng.CRTLottesTargetSize(); w != 0 || h != 0 {
		t.Fatalf("expected nil engine CRTLottesTargetSize() == (0,0), got (%d,%d)", w, h)
	}
	nilEng.SetCRTLottes(true)
	nilEng.SetCRTLottesTargetSize(480, 270)

	e := newTestEngine()
	if e.CRTLottesEnabled() {
		t.Fatal("expected CRT Lottes disabled by default")
	}
	if e.crtBuf != nil {
		t.Fatal("expected crtBuf nil by default")
	}
	if w, h := e.CRTLottesTargetSize(); w != 0 || h != 0 {
		t.Fatalf("expected default target size (0,0), got (%d,%d)", w, h)
	}

	WithCRTLottes(true)(e)
	if !e.CRTLottesEnabled() {
		t.Fatal("expected WithCRTLottes(true) to enable CRT Lottes")
	}

	e.SetCRTLottesTargetSize(480, 270)
	if w, h := e.CRTLottesTargetSize(); w != 480 || h != 270 {
		t.Fatalf("expected target size (480,270), got (%d,%d)", w, h)
	}

	// Non-positive dimensions reset to source fallback (0, 0).
	e.SetCRTLottesTargetSize(0, 270)
	if w, h := e.CRTLottesTargetSize(); w != 0 || h != 0 {
		t.Fatalf("expected non-positive width to reset target size to (0,0), got (%d,%d)", w, h)
	}
	e.SetCRTLottesTargetSize(480, -10)
	if w, h := e.CRTLottesTargetSize(); w != 0 || h != 0 {
		t.Fatalf("expected non-positive height to reset target size to (0,0), got (%d,%d)", w, h)
	}

	// Allocate a dummy crtBuf and cached sub-image and verify SetCRTLottes(false) clears both.
	e.crtBuf = ebiten.NewImage(32, 32)
	e.crtSubImg = e.crtBuf.SubImage(image.Rect(4, 0, 28, 32)).(*ebiten.Image)
	e.crtSubRect = image.Rect(4, 0, 28, 32)
	e.SetCRTLottes(false)
	if e.CRTLottesEnabled() {
		t.Fatal("expected SetCRTLottes(false) to disable CRT Lottes")
	}
	if e.crtBuf != nil {
		t.Fatal("expected SetCRTLottes(false) to nil out crtBuf")
	}
	if e.crtSubImg != nil || e.crtSubRect != (image.Rectangle{}) {
		t.Fatal("expected SetCRTLottes(false) to clear crtSubImg and crtSubRect")
	}
}

func TestComputeCRTViewport(t *testing.T) {
	tests := []struct {
		name             string
		dstW, dstH       int
		targetW, targetH int
		want             image.Rectangle
	}{
		{
			name:    "1920x1080 16:9 fills screen",
			dstW:    1920,
			dstH:    1080,
			targetW: 480,
			targetH: 270,
			want:    image.Rect(0, 0, 1920, 1080),
		},
		{
			name:    "1280x720 16:9 fills screen",
			dstW:    1280,
			dstH:    720,
			targetW: 480,
			targetH: 270,
			want:    image.Rect(0, 0, 1280, 720),
		},
		{
			name:    "1293x293 ultrawide short pillarboxed",
			dstW:    1293,
			dstH:    293,
			targetW: 480,
			targetH: 270,
			want:    image.Rect(386, 0, 907, 293),
		},
		{
			name:    "450x680 narrow portrait letterboxed",
			dstW:    450,
			dstH:    680,
			targetW: 480,
			targetH: 270,
			want:    image.Rect(0, 213, 450, 466),
		},
		{
			name:    "2560x1080 ultrawide pillarboxed",
			dstW:    2560,
			dstH:    1080,
			targetW: 480,
			targetH: 270,
			want:    image.Rect(320, 0, 2240, 1080),
		},
		{
			name:    "100x50 collapsed pillarboxed",
			dstW:    100,
			dstH:    50,
			targetW: 480,
			targetH: 270,
			want:    image.Rect(5, 0, 94, 50),
		},
		{
			name:    "0x0 target falls back to full destination",
			dstW:    1280,
			dstH:    720,
			targetW: 0,
			targetH: 0,
			want:    image.Rect(0, 0, 1280, 720),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := computeCRTViewport(tc.dstW, tc.dstH, tc.targetW, tc.targetH)
			if got != tc.want {
				t.Fatalf("computeCRTViewport(%d,%d,%d,%d) = %v, want %v",
					tc.dstW, tc.dstH, tc.targetW, tc.targetH, got, tc.want)
			}
		})
	}
}

func TestComputeCRTTexSize(t *testing.T) {
	tests := []struct {
		name               string
		dstW, dstH         int
		srcW, srcH         int
		targetW, targetH   int
		wantTexW, wantTexH float32
	}{
		{
			name:     "960x540 16:9 exact 2x phase-locked",
			dstW:     960,
			dstH:     540,
			srcW:     960,
			srcH:     540,
			targetW:  480,
			targetH:  270,
			wantTexW: 480,
			wantTexH: 270,
		},
		{
			name:     "1280x720 16:9 >=2x phase-locked",
			dstW:     1280,
			dstH:     720,
			srcW:     1280,
			srcH:     720,
			targetW:  480,
			targetH:  270,
			wantTexW: 480,
			wantTexH: 270,
		},
		{
			name:     "1920x1080 16:9 exact 4x phase-locked",
			dstW:     1920,
			dstH:     1080,
			srcW:     1920,
			srcH:     1080,
			targetW:  480,
			targetH:  270,
			wantTexW: 480,
			wantTexH: 270,
		},
		{
			name:     "1920x1200 16:10 viewport >=2x phase-locked",
			dstW:     1920,
			dstH:     1200,
			srcW:     1920,
			srcH:     1200,
			targetW:  480,
			targetH:  270,
			wantTexW: 480,
			wantTexH: 270,
		},
		{
			name:     "2560x1080 21:9 ultrawide viewport >=2x phase-locked",
			dstW:     2560,
			dstH:     1080,
			srcW:     2560,
			srcH:     1080,
			targetW:  480,
			targetH:  270,
			wantTexW: 480,
			wantTexH: 270,
		},
		{
			name:     "1293x293 ultrawide short caps scanlines to >=2px each",
			dstW:     1293,
			dstH:     293,
			srcW:     1293,
			srcH:     293,
			targetW:  480,
			targetH:  270,
			wantTexW: float32(146.0 * 480.0 / 270.0),
			wantTexH: 146,
		},
		{
			name:     "450x680 narrow portrait caps scanlines to >=2px each",
			dstW:     450,
			dstH:     680,
			srcW:     450,
			srcH:     680,
			targetW:  480,
			targetH:  270,
			wantTexW: 224,
			wantTexH: 126,
		},
		{
			name:     "100x50 collapsed scales to half viewport height",
			dstW:     100,
			dstH:     50,
			srcW:     100,
			srcH:     50,
			targetW:  480,
			targetH:  270,
			wantTexW: float32(25.0 * 480.0 / 270.0),
			wantTexH: 25,
		},
		{
			name:     "0x0 target falls back to source size",
			dstW:     1920,
			dstH:     1200,
			srcW:     1280,
			srcH:     720,
			targetW:  0,
			targetH:  0,
			wantTexW: 1280,
			wantTexH: 720,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotW, gotH := computeCRTTexSize(tc.dstW, tc.dstH, tc.srcW, tc.srcH, tc.targetW, tc.targetH)
			if math.Abs(float64(gotW-tc.wantTexW)) > 1e-4 || math.Abs(float64(gotH-tc.wantTexH)) > 1e-4 {
				t.Fatalf("computeCRTTexSize(%d,%d,%d,%d,%d,%d) = (%v,%v), want (%v,%v)",
					tc.dstW, tc.dstH, tc.srcW, tc.srcH, tc.targetW, tc.targetH,
					gotW, gotH, tc.wantTexW, tc.wantTexH)
			}
		})
	}
}

func TestLayerSystemDrawSyncsCanvasWithoutLayoutEvent(t *testing.T) {
	e := newTestEngine()
	ls := NewLayerSystem(480, 270)
	defer ls.Dispose()
	ls.Initialize(e.World())

	// Seed initial canvas size as if the window started at 960x540.
	ls.onEngineLayoutChanged(EngineLayoutChangedEvent{Width: 960, Height: 540})
	if ls.screenWidth != 960 || ls.screenHeight != 540 {
		t.Fatalf("expected seeded size (960,540), got (%d,%d)", ls.screenWidth, ls.screenHeight)
	}

	// Draw to a differently sized target without firing EngineLayoutChangedEvent.
	dst := ebiten.NewImage(1293, 293)
	defer dst.Deallocate()
	rdr := NewBatchRenderer()
	rdr.Begin(dst)
	ls.Draw(e.World(), rdr)
	rdr.Flush()

	if ls.screenWidth != 1293 || ls.screenHeight != 293 {
		t.Fatalf("expected LayerSystem.Draw to sync screen size to (1293,293), got (%d,%d)", ls.screenWidth, ls.screenHeight)
	}
	wantScale := float64(293) / float64(270)
	if math.Abs(ls.canvas.GetScale().X-wantScale) > 1e-6 || math.Abs(ls.canvas.GetScale().Y-wantScale) > 1e-6 {
		t.Fatalf("expected synced canvas scale (%v,%v), got %v", wantScale, wantScale, ls.canvas.GetScale())
	}
	wantTopLeftX := (1293.0 - 480.0*wantScale) * 0.5
	if math.Abs(ls.canvas.GetTopLeft().X-wantTopLeftX) > 1e-6 || math.Abs(ls.canvas.GetTopLeft().Y) > 1e-6 {
		t.Fatalf("expected synced canvas topLeft (%v,0), got %v", wantTopLeftX, ls.canvas.GetTopLeft())
	}
}

func TestEngineDrawWithCRTOffLeavesBufferNil(t *testing.T) {
	e := newTestEngine()
	screen := ebiten.NewImage(320, 180)
	defer screen.Deallocate()

	e.Draw(screen)
	if e.crtBuf != nil {
		t.Fatal("expected Engine.Draw with CRT disabled to leave crtBuf nil")
	}

	// Verify Dispose also cleans up crtBuf if present.
	e.crtBuf = ebiten.NewImage(16, 16)
	e.Dispose()
	if e.crtBuf != nil {
		t.Fatal("expected Engine.Dispose to deallocate and nil out crtBuf")
	}
}

func TestEngineLayoutChangeDisposesMismatchedCRTBufAndIsRunning(t *testing.T) {
	var nilEng *Engine
	if nilEng.IsRunning() {
		t.Fatal("expected nil engine IsRunning() to be false")
	}

	e := newTestEngine()
	if e.IsRunning() {
		t.Fatal("expected new engine IsRunning() to be false before InitializeSystems")
	}
	e.InitializeSystems()
	if !e.IsRunning() {
		t.Fatal("expected IsRunning() to be true after InitializeSystems")
	}

	// Matching dimensions keep crtBuf intact across layout change.
	e.crtBuf = ebiten.NewImage(64, 36)
	e.hiResWidth, e.hiResHeight = 64, 36
	e.layoutHasChanged = true
	if err := e.Update(); err != nil {
		t.Fatalf("unexpected Update error: %v", err)
	}
	if e.crtBuf == nil {
		t.Fatal("expected matching crtBuf to be retained on layout change")
	}

	// Mismatched dimensions dispose and nil crtBuf so the next CRT draw allocates cleanly.
	e.hiResWidth, e.hiResHeight = 128, 72
	e.layoutHasChanged = true
	if err := e.Update(); err != nil {
		t.Fatalf("unexpected Update error: %v", err)
	}
	if e.crtBuf != nil {
		t.Fatal("expected mismatched crtBuf to be disposed and nilled on layout change")
	}
}
