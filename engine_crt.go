package katsu2d

import (
	"math"

	"github.com/hajimehoshi/ebiten/v2"
)

// WithCRTLottes enables or disables the engine-level final-frame CRT Lottes post-process.
// When enabled, only the scene pass (and below-overlay transitions) are filtered so
// overlay HUD and UI text drawn on top remain sharp.
func WithCRTLottes(enabled bool) Option {
	return func(e *Engine) {
		e.SetCRTLottes(enabled)
	}
}

// SetCRTLottes toggles the engine-level final-frame CRT Lottes post-process.
// Disabling it immediately deallocates the internal offscreen buffer.
// Shader compilation is deferred until the first rendered CRT frame so calling
// this before RunGame or in headless tests is safe.
func (e *Engine) SetCRTLottes(enabled bool) {
	if e == nil {
		return
	}
	e.crtLottesEnabled = enabled
	if !enabled {
		e.disposeCRT()
	}
}

// CRTLottesEnabled reports whether the engine-level CRT Lottes post-process is enabled.
func (e *Engine) CRTLottesEnabled() bool {
	return e != nil && e.crtLottesEnabled
}

// SetCRTLottesTargetSize sets the logical emulated pixel dimensions used to align
// CRT Lottes scanlines with the letterboxed viewport aspect ratio.
// Values <= 0 fall back to the source buffer dimensions.
func (e *Engine) SetCRTLottesTargetSize(w, h int) {
	if e == nil {
		return
	}
	if w <= 0 || h <= 0 {
		e.crtTargetW = 0
		e.crtTargetH = 0
		return
	}
	e.crtTargetW = w
	e.crtTargetH = h
}

// CRTLottesTargetSize returns the configured logical emulated pixel dimensions
// for the CRT Lottes post-process (0, 0 means source-size fallback).
func (e *Engine) CRTLottesTargetSize() (int, int) {
	if e == nil {
		return 0, 0
	}
	return e.crtTargetW, e.crtTargetH
}

func (e *Engine) initCRTResources() {
	if e.crtResourcesInit {
		return
	}
	e.crtResourcesInit = true
	e.crtInds = [6]uint16{0, 1, 3, 3, 1, 2}
	for i := range e.crtVerts {
		e.crtVerts[i].ColorR = 1
		e.crtVerts[i].ColorG = 1
		e.crtVerts[i].ColorB = 1
		e.crtVerts[i].ColorA = 1
	}
	// Pre-bind slice headers pointing to the struct-embedded backing arrays so
	// updating uniforms each frame performs zero heap allocations.
	e.crtShaderOpts.Uniforms = map[string]any{
		"ScreenSize":  e.crtScreenSize[:],
		"TextureSize": e.crtTexSize[:],
	}
}

func (e *Engine) disposeCRT() {
	if e.crtBuf != nil {
		e.crtBuf.Deallocate()
		e.crtBuf = nil
	}
}

// computeCRTTexSize computes the emulated pixel dimensions passed as TextureSize
// to SF_CrtLottes so scanlines align 1:1 with letterboxed logical pixel rows.
// When the destination is smaller than the logical target (scale < 1.0),
// TextureSize is clamped to (dstW, dstH) so scanlines never exceed output pixels.
func computeCRTTexSize(dstW, dstH, srcW, srcH, targetW, targetH int) (float32, float32) {
	if targetW > 0 && targetH > 0 && dstW > 0 && dstH > 0 {
		scale := math.Min(float64(dstW)/float64(targetW), float64(dstH)/float64(targetH))
		if scale > 0 {
			texW := float32(float64(dstW) / scale)
			texH := float32(float64(dstH) / scale)
			if scale < 1.0 {
				texW = min(texW, float32(dstW))
				texH = min(texH, float32(dstH))
			}
			return texW, texH
		}
	}
	return float32(srcW), float32(srcH)
}

func (e *Engine) drawSceneWithCRT(screen *ebiten.Image, belowTr *sceneTransitionController) {
	bounds := screen.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		e.drawBackgroundAndScene(screen)
		if belowTr != nil {
			belowTr.draw(screen)
		}
		return
	}

	recreated := e.crtBuf == nil || e.crtBuf.Bounds().Dx() != w || e.crtBuf.Bounds().Dy() != h
	e.crtBuf = ensureOffscreenTarget(e.crtBuf, w, h)
	if e.crtBuf == nil {
		e.drawBackgroundAndScene(screen)
		if belowTr != nil {
			belowTr.draw(screen)
		}
		return
	}

	// Unmanaged offscreen targets are not auto-cleared by Ebitengine and may hold
	// stale GPU memory after (re)creation; clear on allocation or when clearing each frame.
	if recreated || (e.clearColor == nil && e.clearScreenEachFrame) {
		e.crtBuf.Clear()
	}

	e.drawBackgroundAndScene(e.crtBuf)
	if belowTr != nil {
		belowTr.draw(e.crtBuf)
	}
	e.drawCRTPostProcess(e.crtBuf, screen)
}

func (e *Engine) drawCRTPostProcess(src, dst *ebiten.Image) {
	if src == nil || dst == nil {
		return
	}
	dstB := dst.Bounds()
	dstW, dstH := dstB.Dx(), dstB.Dy()
	if dstW <= 0 || dstH <= 0 {
		return
	}

	// When shrunk smaller than the logical target (scale < 1.0), CRT scanlines cannot
	// resolve cleanly without moiré; fall back to a zero-alloc linear blit.
	if e.crtTargetW > 0 && e.crtTargetH > 0 {
		scale := math.Min(float64(dstW)/float64(e.crtTargetW), float64(dstH)/float64(e.crtTargetH))
		if scale < 0.999 {
			e.crtLinearOpts.GeoM.Reset()
			e.crtLinearOpts.Filter = ebiten.FilterLinear
			if srcB := src.Bounds(); srcB.Dx() > 0 && srcB.Dy() > 0 && (srcB.Dx() != dstW || srcB.Dy() != dstH) {
				e.crtLinearOpts.GeoM.Scale(float64(dstW)/float64(srcB.Dx()), float64(dstH)/float64(srcB.Dy()))
			}
			if dstB.Min.X != 0 || dstB.Min.Y != 0 {
				e.crtLinearOpts.GeoM.Translate(float64(dstB.Min.X), float64(dstB.Min.Y))
			}
			dst.DrawImage(src, &e.crtLinearOpts)
			return
		}
	}

	if shaders[SF_CrtLottes] == nil {
		compileShader(SF_CrtLottes)
	}
	if shaders[SF_CrtLottes] == nil {
		dst.DrawImage(src, nil)
		return
	}

	e.initCRTResources()
	srcB := src.Bounds()
	texW, texH := computeCRTTexSize(dstW, dstH, srcB.Dx(), srcB.Dy(), e.crtTargetW, e.crtTargetH)

	dstMinX, dstMinY := float32(dstB.Min.X), float32(dstB.Min.Y)
	dstMaxX, dstMaxY := float32(dstB.Max.X), float32(dstB.Max.Y)
	srcMinX, srcMinY := float32(srcB.Min.X), float32(srcB.Min.Y)
	srcMaxX, srcMaxY := float32(srcB.Max.X), float32(srcB.Max.Y)

	e.crtVerts[0].DstX, e.crtVerts[0].DstY = dstMinX, dstMinY
	e.crtVerts[0].SrcX, e.crtVerts[0].SrcY = srcMinX, srcMinY
	e.crtVerts[1].DstX, e.crtVerts[1].DstY = dstMaxX, dstMinY
	e.crtVerts[1].SrcX, e.crtVerts[1].SrcY = srcMaxX, srcMinY
	e.crtVerts[2].DstX, e.crtVerts[2].DstY = dstMaxX, dstMaxY
	e.crtVerts[2].SrcX, e.crtVerts[2].SrcY = srcMaxX, srcMaxY
	e.crtVerts[3].DstX, e.crtVerts[3].DstY = dstMinX, dstMaxY
	e.crtVerts[3].SrcX, e.crtVerts[3].SrcY = srcMinX, srcMaxY

	e.crtScreenSize[0], e.crtScreenSize[1] = float32(dstW), float32(dstH)
	e.crtTexSize[0], e.crtTexSize[1] = texW, texH
	e.crtShaderOpts.Images[0] = src
	dst.DrawTrianglesShader(e.crtVerts[:], e.crtInds[:], shaders[SF_CrtLottes], &e.crtShaderOpts)
	e.crtShaderOpts.Images[0] = nil
}
