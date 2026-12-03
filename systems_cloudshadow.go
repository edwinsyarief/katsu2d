package katsu2d

import (
	_ "embed"
	"math"
	"sync"

	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

//go:embed internal_assets/shaders/cloud_shadow.kage
var cloudShadowShaderSrc []byte

var (
	cloudShadowShaderOnce sync.Once
	cloudShadowShader     *ebiten.Shader
	cloudShadowShaderErr  error
)

func getCloudShadowShader() (*ebiten.Shader, error) {
	cloudShadowShaderOnce.Do(func() {
		cloudShadowShader, cloudShadowShaderErr = ebiten.NewShader(cloudShadowShaderSrc)
	})
	return cloudShadowShader, cloudShadowShaderErr
}

// CloudShadowSystem simulates monotonic wind-steered cloud drift and renders world-anchored
// daylight cloud shadows in a single fullscreen Kage shader pass with zero per-frame allocations.
type CloudShadowSystem struct {
	filter             *teishoku.Filter[CloudShadowComponent]
	windFilter         *teishoku.Filter[WindControllerComponent]
	camHandle          teishoku.ResourceHandle[ActiveCamera]
	dayNightHandle     teishoku.ResourceHandle[ActiveDayNight]
	shaderOpts         ebiten.DrawRectShaderOptions
	uScreenSize        [2]float32
	uCamMin            [2]float32
	uCamSpan           [2]float32
	uCloudOffset       [2]float32
	uShadowColor       [3]float32
	daylightMultiplier float64
	daylightSet        bool
	initialized        bool
}

// NewCloudShadowSystem creates a new CloudShadowSystem with pre-allocated shader uniform storage.
func NewCloudShadowSystem() *CloudShadowSystem {
	s := &CloudShadowSystem{
		daylightMultiplier: 1.0,
		daylightSet:        true,
	}
	s.initUniforms()
	return s
}

func (s *CloudShadowSystem) initUniforms() {
	if s.shaderOpts.Uniforms == nil {
		s.shaderOpts.Uniforms = make(map[string]any, 9)
	}
	s.shaderOpts.Blend = ebiten.BlendSourceOver
	s.shaderOpts.Uniforms["ScreenSize"] = s.uScreenSize[:]
	s.shaderOpts.Uniforms["CamMin"] = s.uCamMin[:]
	s.shaderOpts.Uniforms["CamSpan"] = s.uCamSpan[:]
	s.shaderOpts.Uniforms["CloudOffset"] = s.uCloudOffset[:]
	s.shaderOpts.Uniforms["ShadowColor"] = s.uShadowColor[:]
	s.shaderOpts.Uniforms["CloudScale"] = float32(460.0)
	s.shaderOpts.Uniforms["Coverage"] = float32(0.44)
	s.shaderOpts.Uniforms["Opacity"] = float32(0.32)
	s.shaderOpts.Uniforms["Softness"] = float32(0.18)
}

// SetDaylightMultiplier sets the global daylight attenuation factor [0..1] applied to
// all CloudShadowComponents that have SyncWithDaylight enabled.
func (s *CloudShadowSystem) SetDaylightMultiplier(mult float64) {
	if s == nil {
		return
	}
	s.daylightMultiplier = Clamp(mult, 0.0, 1.0)
	s.daylightSet = true
}

// Initialize caches the ECS filters and resource handles required by CloudShadowSystem.
func (s *CloudShadowSystem) Initialize(w *teishoku.World) {
	if s.initialized || w == nil {
		return
	}
	if s.shaderOpts.Uniforms == nil {
		s.initUniforms()
	}
	if !s.daylightSet {
		s.daylightMultiplier = 1.0
		s.daylightSet = true
	}
	s.filter = teishoku.NewFilter[CloudShadowComponent](w)
	s.windFilter = teishoku.NewFilter[WindControllerComponent](w)
	s.camHandle = teishoku.UseResource[ActiveCamera](w.Resources())
	s.dayNightHandle = teishoku.UseResource[ActiveDayNight](w.Resources())
	s.initialized = true
}

func (s *CloudShadowSystem) findWindController() *WindControllerComponent {
	if s.windFilter == nil {
		return nil
	}
	chunks := s.windFilter.Chunks()
	for chunks.Next() {
		ctrls := chunks.Get()
		if len(ctrls) > 0 {
			return &ctrls[0]
		}
	}
	return nil
}

// Update advances cloud shadow drift monotonically in world space, optionally steering
// smoothly from WindControllerComponent without phase jumps.
func (s *CloudShadowSystem) Update(w *teishoku.World, dt float64) {
	if w == nil || dt <= 0 {
		return
	}
	if !s.initialized {
		s.Initialize(w)
	}

	wind := s.findWindController()
	steerT := Clamp(1.0-math.Exp(-2.2*dt), 0.0, 1.0)

	s.filter.EachChunk(func(clouds []CloudShadowComponent) {
		for i := range clouds {
			c := &clouds[i]
			if !c.Enabled {
				continue
			}

			targetDir := c.Direction
			if targetDir.IsZero() {
				targetDir = V(1.0, 0.25).Normalize()
			} else {
				targetDir = targetDir.Normalize()
			}
			targetSpd := math.Max(0.0, c.Speed)

			if c.SyncWithWind && wind != nil {
				wDir := wind.Direction
				if !wDir.IsZero() {
					targetDir = wDir.Normalize()
				}
				wStr := Clamp(wind.Strength, 0.0, 2.0)
				wSpd := math.Max(0.25, wind.Speed)
				targetSpd = math.Max(0.0, c.Speed) * (0.45 + wStr*0.85) * wSpd
			}

			if !c.driftInitialized {
				c.currentDirX = targetDir.X
				c.currentDirY = targetDir.Y
				c.currentSpeed = targetSpd
				c.driftInitialized = true
			} else {
				dx := Lerp(c.currentDirX, targetDir.X, steerT)
				dy := Lerp(c.currentDirY, targetDir.Y, steerT)
				dLen := math.Hypot(dx, dy)
				if dLen > 1e-6 {
					c.currentDirX = dx / dLen
					c.currentDirY = dy / dLen
				}
				c.currentSpeed = Lerp(c.currentSpeed, targetSpd, steerT)
			}

			c.offsetX += c.currentDirX * c.currentSpeed * dt
			c.offsetY += c.currentDirY * c.currentSpeed * dt
		}
	})
}

func computeCloudShadowCamParams(invCam Matrix, sw, sh int) (camMin, camSpan Vector) {
	wx0, wy0 := invCam.Apply(0, 0)
	wx1, wy1 := invCam.Apply(float64(sw), float64(sh))
	return V(wx0, wy0), V(wx1-wx0, wy1-wy0)
}

func cloudShadowWorldPos(invCam Matrix, sw, sh int, screenX, screenY float64) Vector {
	camMin, camSpan := computeCloudShadowCamParams(invCam, sw, sh)
	u := screenX / math.Max(float64(sw), 1.0)
	v := screenY / math.Max(float64(sh), 1.0)
	return V(camMin.X+u*camSpan.X, camMin.Y+v*camSpan.Y)
}

// Draw flushes pending batched geometry and renders active world-anchored cloud shadows
// onto the BatchRenderer target screen with a single DrawRectShader call per component.
func (s *CloudShadowSystem) Draw(w *teishoku.World, rdr *BatchRenderer) {
	if w == nil || rdr == nil {
		return
	}
	if !s.initialized {
		s.Initialize(w)
	}
	screen := rdr.GetScreen()
	if screen == nil {
		return
	}
	bounds := screen.Bounds()
	sw, sh := bounds.Dx(), bounds.Dy()
	if sw <= 0 || sh <= 0 {
		return
	}

	shader, err := getCloudShadowShader()
	if err != nil || shader == nil {
		return
	}

	var invCam Matrix
	if viewMat, hasView := rdr.GetViewMatrix(); hasView {
		invCam = viewMat
		invCam.Invert()
	} else {
		cam := s.camHandle.Get()
		if cam == nil {
			if c := GetActiveCamera(w); c != nil {
				s.camHandle = teishoku.UseResource[ActiveCamera](w.Resources())
				cam = c
			}
		}
		if cam != nil && cam.HasCamera {
			invCam = cam.InvViewMatrix
		}
	}

	camMin, camSpan := computeCloudShadowCamParams(invCam, sw, sh)
	s.uScreenSize[0] = float32(sw)
	s.uScreenSize[1] = float32(sh)
	s.uCamMin[0] = float32(camMin.X)
	s.uCamMin[1] = float32(camMin.Y)
	s.uCamSpan[0] = float32(camSpan.X)
	s.uCamSpan[1] = float32(camSpan.Y)

	adn := s.dayNightHandle.Get()
	if adn == nil {
		if dn, _ := teishoku.GetResource[ActiveDayNight](w.Resources()); dn != nil {
			s.dayNightHandle = teishoku.UseResource[ActiveDayNight](w.Resources())
			adn = dn
		}
	}

	flushed := false
	const inv255 = float32(1.0 / 255.0)

	s.filter.EachChunk(func(clouds []CloudShadowComponent) {
		for i := range clouds {
			c := &clouds[i]
			if !c.Enabled {
				continue
			}

			effOpacity := Clamp(c.Opacity, 0.0, 1.0)
			if c.SyncWithDaylight {
				dayMult := Clamp(c.DaylightMultiplier*s.daylightMultiplier, 0.0, 1.0)
				if adn != nil && adn.Active {
					dayMult *= Clamp(adn.DaylightFactor, 0.0, 1.0)
				}
				effOpacity *= dayMult
			}
			coverage := Clamp(c.Coverage, 0.0, 1.0)
			if effOpacity <= 0.001 || coverage <= 0.001 {
				continue
			}

			if !flushed {
				rdr.Flush()
				flushed = true
			}

			scale := c.Scale
			if scale <= 1.0 {
				scale = 460.0
			}
			softness := c.Softness
			if softness <= 0.001 {
				softness = 0.18
			}

			s.uCloudOffset[0] = float32(c.offsetX)
			s.uCloudOffset[1] = float32(c.offsetY)
			s.uShadowColor[0] = float32(c.Color.R) * inv255
			s.uShadowColor[1] = float32(c.Color.G) * inv255
			s.uShadowColor[2] = float32(c.Color.B) * inv255

			s.shaderOpts.Uniforms["CloudScale"] = float32(scale)
			s.shaderOpts.Uniforms["Coverage"] = float32(coverage)
			s.shaderOpts.Uniforms["Opacity"] = float32(effOpacity)
			s.shaderOpts.Uniforms["Softness"] = float32(softness)

			screen.DrawRectShader(sw, sh, shader, &s.shaderOpts)
		}
	})
}
