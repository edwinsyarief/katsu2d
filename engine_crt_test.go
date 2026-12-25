package katsu2d

import (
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

	// Allocate a dummy crtBuf and verify SetCRTLottes(false) deallocates and clears it.
	e.crtBuf = ebiten.NewImage(32, 32)
	e.SetCRTLottes(false)
	if e.CRTLottesEnabled() {
		t.Fatal("expected SetCRTLottes(false) to disable CRT Lottes")
	}
	if e.crtBuf != nil {
		t.Fatal("expected SetCRTLottes(false) to nil out crtBuf")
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
			name:     "960x540 16:9 with 480x270 target",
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
			name:     "1920x1080 16:9 with 480x270 target",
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
			name:     "1920x1200 16:10 with 480x270 target",
			dstW:     1920,
			dstH:     1200,
			srcW:     1920,
			srcH:     1200,
			targetW:  480,
			targetH:  270,
			wantTexW: 480,
			wantTexH: 300,
		},
		{
			name:     "2560x1080 21:9 ultrawide with 480x270 target",
			dstW:     2560,
			dstH:     1080,
			srcW:     2560,
			srcH:     1080,
			targetW:  480,
			targetH:  270,
			wantTexW: 640,
			wantTexH: 270,
		},
		{
			name:     "240x135 sub-target 16:9 clamps to destination size",
			dstW:     240,
			dstH:     135,
			srcW:     240,
			srcH:     135,
			targetW:  480,
			targetH:  270,
			wantTexW: 240,
			wantTexH: 135,
		},
		{
			name:     "640x200 sub-target wide clamps to destination size",
			dstW:     640,
			dstH:     200,
			srcW:     640,
			srcH:     200,
			targetW:  480,
			targetH:  270,
			wantTexW: 640,
			wantTexH: 200,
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
