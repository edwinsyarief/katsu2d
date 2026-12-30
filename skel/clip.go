package skel

import "sort"

// CurveType specifies the interpolation curve between adjacent animation keyframes.
type CurveType uint8

const (
	CurveLinear CurveType = iota
	CurveStepped
	CurveSmoothStep
	CurveCubicBezier
)

// Vec3Key is a translation or scale keyframe at Time (seconds).
type Vec3Key struct {
	Time               float64
	Value              Vec3
	Curve              CurveType
	Cx1, Cy1, Cx2, Cy2 float64
}

// QuatKey is a quaternion rotation keyframe at Time (seconds).
type QuatKey struct {
	Time               float64
	Value              Quat
	Curve              CurveType
	Cx1, Cy1, Cx2, Cy2 float64
}

// BoneTrack holds position, rotation, and scale keyframe tracks targeting BoneIndex.
type BoneTrack struct {
	BoneIndex int
	PosKeys   []Vec3Key
	RotKeys   []QuatKey
	ScaleKeys []Vec3Key
}

// EventKey defines a timestamped animation event (e.g., "footstep_l", "swing_hit", "swim_stroke").
type EventKey struct {
	Time     float64
	Name     string
	FloatVal float64
}

// AnimationClip stores immutable keyframe tracks and events for a single animation action.
type AnimationClip struct {
	Name     string
	Duration float64
	Loop     bool
	Tracks   []BoneTrack
	Events   []EventKey
}

// NewAnimationClip constructs a clip and ensures events are sorted chronologically once at creation.
func NewAnimationClip(name string, duration float64, loop bool, tracks []BoneTrack, events []EventKey) *AnimationClip {
	if len(events) > 1 {
		sort.SliceStable(events, func(i, j int) bool {
			return events[i].Time < events[j].Time
		})
	}
	return &AnimationClip{
		Name:     name,
		Duration: duration,
		Loop:     loop,
		Tracks:   tracks,
		Events:   events,
	}
}

// SamplePose evaluates all tracks in c at time t into outPos, outRot, and outScale.
// Unkeyed channels remain untouched in the destination slices (initialize to bind pose first).
func (c *AnimationClip) SamplePose(t float64, outPos []Vec3, outRot []Quat, outScale []Vec3) {
	if c == nil {
		return
	}
	sampleT := c.clampTime(t)
	for i := range c.Tracks {
		tr := &c.Tracks[i]
		bi := tr.BoneIndex
		if bi < 0 || bi >= len(outPos) {
			continue
		}
		if len(tr.PosKeys) > 0 {
			outPos[bi] = sampleVec3Keys(tr.PosKeys, sampleT)
		}
		if len(tr.RotKeys) > 0 {
			outRot[bi] = sampleQuatKeys(tr.RotKeys, sampleT)
		}
		if len(tr.ScaleKeys) > 0 {
			outScale[bi] = sampleVec3Keys(tr.ScaleKeys, sampleT)
		}
	}
}

func (c *AnimationClip) clampTime(t float64) float64 {
	if c.Duration <= 0 {
		return 0
	}
	if c.Loop {
		m := modPositive(t, c.Duration)
		return m
	}
	return Clamp(t, 0, c.Duration)
}

func modPositive(x, m float64) float64 {
	if m <= 0 {
		return 0
	}
	q := int64(x / m)
	r := x - float64(q)*m
	if r < 0 {
		r += m
	} else if r >= m {
		r -= m
	}
	return r
}

func evalCurve(curve CurveType, u, cx1, cy1, cx2, cy2 float64) float64 {
	switch curve {
	case CurveStepped:
		if u >= 1.0 {
			return 1.0
		}
		return 0.0
	case CurveSmoothStep:
		return u * u * (3.0 - 2.0*u)
	case CurveCubicBezier:
		return CubicBezierEval(u, cx1, cy1, cx2, cy2)
	default:
		return u
	}
}

func sampleVec3Keys(keys []Vec3Key, t float64) Vec3 {
	n := len(keys)
	if n == 1 || t <= keys[0].Time {
		return keys[0].Value
	}
	if t >= keys[n-1].Time {
		return keys[n-1].Value
	}
	lo, hi := 0, n-1
	for lo+1 < hi {
		mid := (lo + hi) >> 1
		if keys[mid].Time <= t {
			lo = mid
		} else {
			hi = mid
		}
	}
	k0, k1 := &keys[lo], &keys[hi]
	span := k1.Time - k0.Time
	if span <= mathEps {
		return k1.Value
	}
	u := Clamp((t-k0.Time)/span, 0, 1)
	e := evalCurve(k0.Curve, u, k0.Cx1, k0.Cy1, k0.Cx2, k0.Cy2)
	return k0.Value.Lerp(k1.Value, e)
}

func sampleQuatKeys(keys []QuatKey, t float64) Quat {
	n := len(keys)
	if n == 1 || t <= keys[0].Time {
		return keys[0].Value.Normalize()
	}
	if t >= keys[n-1].Time {
		return keys[n-1].Value.Normalize()
	}
	lo, hi := 0, n-1
	for lo+1 < hi {
		mid := (lo + hi) >> 1
		if keys[mid].Time <= t {
			lo = mid
		} else {
			hi = mid
		}
	}
	k0, k1 := &keys[lo], &keys[hi]
	span := k1.Time - k0.Time
	if span <= mathEps {
		return k1.Value.Normalize()
	}
	u := Clamp((t-k0.Time)/span, 0, 1)
	e := evalCurve(k0.Curve, u, k0.Cx1, k0.Cy1, k0.Cx2, k0.Cy2)
	return k0.Value.Normalize().Slerp(k1.Value.Normalize(), e)
}
