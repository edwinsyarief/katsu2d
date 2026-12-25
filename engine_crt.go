package katsu2d

import (
	"image"
	"image/color"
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
	e.crtSubImg = nil
	e.crtSubRect = image.Rectangle{}
	if e.crtBuf != nil {
		e.crtBuf.Deallocate()
		e.crtBuf = nil
	}
}

// computeCRTViewport returns the aspect-preserving centered viewport rectangle
// within (dstW, dstH) for the configured logical target size (targetW, targetH).
// When target or destination dimensions are non-positive, it returns the full
// destination rectangle.
func computeCRTViewport(dstW, dstH, targetW, targetH int) image.Rectangle {
	if targetW <= 0 || targetH <= 0 || dstW <= 0 || dstH <= 0 {
		return image.Rect(0, 0, max(0, dstW), max(0, dstH))
	}
	scale := math.Min(float64(dstW)/float64(targetW), float64(dstH)/float64(targetH))
	vpW := max(1, min(dstW, int(math.Round(float64(targetW)*scale))))
	vpH := max(1, min(dstH, int(math.Round(float64(targetH)*scale))))
	vpX := (dstW - vpW) / 2
	vpY := (dstH - vpH) / 2
	return image.Rect(vpX, vpY, vpX+vpW, vpY+vpH)
}

// computeCRTViewportTexSize returns the emulated pixel dimensions for SF_CrtLottes
// inside a viewport of size (vpW, vpH) targeting (targetW, targetH).
// At >= 2x scale it returns the exact target size for 1:1 phase-locked scanlines;
// below 2x scale it caps emulated lines so each scanline gets at least 2 output pixels.
func computeCRTViewportTexSize(vpW, vpH, targetW, targetH int) (float32, float32) {
	if targetW <= 0 || targetH <= 0 || vpW <= 0 || vpH <= 0 {
		return float32(max(0, vpW)), float32(max(0, vpH))
	}
	if vpW >= targetW*2 && vpH >= targetH*2 {
		return float32(targetW), float32(targetH)
	}
	effH := math.Min(float64(targetH), math.Floor(float64(vpH)/2.0))
	if effH < 64 {
		effH = math.Min(float64(targetH), float64(vpH)*0.5)
	}
	effW := effH * (float64(targetW) / float64(targetH))
	if maxW := float64(vpW) * 0.5; effW > maxW && maxW > 0 {
		effW = maxW
		effH = effW * (float64(targetH) / float64(targetW))
	}
	return float32(effW), float32(effH)
}

// computeCRTTexSize computes the emulated pixel dimensions passed as TextureSize
// to SF_CrtLottes for the aspect-preserving viewport inside (dstW, dstH).
func computeCRTTexSize(dstW, dstH, srcW, srcH, targetW, targetH int) (float32, float32) {
	if targetW > 0 && targetH > 0 && dstW > 0 && dstH > 0 {
		vp := computeCRTViewport(dstW, dstH, targetW, targetH)
		return computeCRTViewportTexSize(vp.Dx(), vp.Dy(), targetW, targetH)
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
	if recreated {
		e.crtSubImg = nil
		e.crtSubRect = image.Rectangle{}
	}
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

	vpRect := computeCRTViewport(dstW, dstH, e.crtTargetW, e.crtTargetH)
	// When collapsed to extreme miniature, fall back to a zero-alloc linear blit.
	if vpRect.Dx() < 120 || vpRect.Dy() < 68 {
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

	if shaders[SF_CrtLottes] == nil {
		compileShader(SF_CrtLottes)
	}
	if shaders[SF_CrtLottes] == nil {
		dst.DrawImage(src, nil)
		return
	}

	e.initCRTResources()
	if vpRect != image.Rect(0, 0, dstW, dstH) {
		if e.clearColor != nil {
			dst.Fill(e.clearColor)
		} else {
			dst.Fill(color.Black)
		}
	}

	srcB := src.Bounds()
	shaderSrc := src
	if src == e.crtBuf && vpRect != image.Rect(0, 0, srcB.Dx(), srcB.Dy()) && vpRect.In(srcB) {
		if e.crtSubImg == nil || e.crtSubRect != vpRect {
			e.crtSubImg = e.crtBuf.SubImage(vpRect).(*ebiten.Image)
			e.crtSubRect = vpRect
		}
		shaderSrc = e.crtSubImg
	}

	sb := shaderSrc.Bounds()
	var texW, texH float32
	if e.crtTargetW > 0 && e.crtTargetH > 0 {
		texW, texH = computeCRTViewportTexSize(vpRect.Dx(), vpRect.Dy(), e.crtTargetW, e.crtTargetH)
	} else {
		texW, texH = float32(sb.Dx()), float32(sb.Dy())
	}

	dstMinX, dstMinY := float32(dstB.Min.X+vpRect.Min.X), float32(dstB.Min.Y+vpRect.Min.Y)
	dstMaxX, dstMaxY := float32(dstB.Min.X+vpRect.Max.X), float32(dstB.Min.Y+vpRect.Max.Y)
	srcMinX, srcMinY := float32(sb.Min.X), float32(sb.Min.Y)
	srcMaxX, srcMaxY := float32(sb.Max.X), float32(sb.Max.Y)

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
	e.crtShaderOpts.Images[0] = shaderSrc
	dst.DrawTrianglesShader(e.crtVerts[:], e.crtInds[:], shaders[SF_CrtLottes], &e.crtShaderOpts)
	e.crtShaderOpts.Images[0] = nil
}
