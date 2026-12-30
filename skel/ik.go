package skel

import "math"

// IKConstraintDef defines an analytical 2-bone 3D inverse kinematics constraint.
type IKConstraintDef struct {
	Name       string
	UpperBone  int
	LowerBone  int
	EndBone    int // -1 uses LowerBone's local +Z tip at Bones[LowerBone].Length.
	TargetPos  Vec3
	TargetBone int // -1 uses per-instance target override or TargetPos.
	PoleDir    Vec3
	Mix        float64
	Softness   float64
	Enabled    bool
}

// LookAtConstraintDef defines a clamped 3D Look-At constraint aiming a bone toward a target.
type LookAtConstraintDef struct {
	Name         string
	Bone         int
	TargetPos    Vec3
	TargetBone   int // -1 uses per-instance target override or TargetPos.
	LocalForward Vec3
	LocalUp      Vec3
	MaxYawDeg    float64
	MaxPitchDeg  float64
	Mix          float64
	Enabled      bool
}

// SpringConstraintDef defines a spring-damper secondary physics bone (backpacks, coat hems, lanterns, hair).
type SpringConstraintDef struct {
	Name          string
	Bone          int
	Stiffness     float64
	Damping       float64
	Gravity       Vec3
	WindInfluence float64
	MaxAngleDeg   float64
	RestDir       Vec3
	Enabled       bool
}

type springBoneState struct {
	initialized bool
	tipPos      Vec3
	tipVel      Vec3
}

func (inst *SkeletonInstance) applyConstraints(dt float64) {
	data := inst.data

	// 1. Analytical 2-bone 3D IK constraints.
	for i := range data.IKConstraints {
		if !inst.ikEnabled[i] {
			continue
		}
		mix := Clamp(inst.ikMix[i], 0, 1)
		if mix <= 1e-6 {
			continue
		}
		def := &data.IKConstraints[i]
		target := inst.ikTargets[i]
		if def.TargetBone >= 0 && def.TargetBone < len(inst.World) {
			target = inst.World[def.TargetBone].Pos
		}
		inst.solveIK2Bone(def, target, mix)
	}

	// 2. Clamped Look-At constraints.
	for i := range data.LookAtConstraints {
		if !inst.lookAtEnabled[i] {
			continue
		}
		mix := Clamp(inst.lookAtMix[i], 0, 1)
		if mix <= 1e-6 {
			continue
		}
		def := &data.LookAtConstraints[i]
		target := inst.lookAtTargets[i]
		if def.TargetBone >= 0 && def.TargetBone < len(inst.World) {
			target = inst.World[def.TargetBone].Pos
		}
		inst.solveLookAt(def, target, mix)
	}

	// 3. Secondary spring-damper physics bones.
	for i := range data.SpringConstraints {
		def := &data.SpringConstraints[i]
		if !def.Enabled {
			continue
		}
		inst.solveSpring(def, &inst.springState[i], dt)
	}
}

func (inst *SkeletonInstance) solveIK2Bone(def *IKConstraintDef, target Vec3, mix float64) {
	data := inst.data
	uIdx := def.UpperBone
	lIdx := def.LowerBone
	if uIdx < 0 || lIdx < 0 || uIdx >= len(inst.World) || lIdx >= len(inst.World) {
		return
	}

	origUpperRot := inst.World[uIdx].Rot
	origLowerRot := inst.World[lIdx].Rot

	p0 := inst.World[uIdx].Pos
	p1 := inst.World[lIdx].Pos
	p2 := inst.endPosWorld(lIdx, def.EndBone)

	l1Vec := p1.Sub(p0)
	l2Vec := p2.Sub(p1)
	l1 := l1Vec.Len()
	l2 := l2Vec.Len()
	if l1 <= mathEps || l2 <= mathEps {
		return
	}

	toT := target.Sub(p0)
	rawDist := toT.Len()
	dir := toT.NormalizeOr(l1Vec.NormalizeOr(Vec3{0, 0, -1}))

	dMin := math.Abs(l1-l2) + 1e-4
	maxReach := l1 + l2
	dMax := maxReach - 1e-4
	dist := rawDist

	// Soft-IK damping near full extension prevents hard knee/elbow pops.
	if def.Softness > 0 {
		softStart := maxReach * (1.0 - def.Softness)
		if dist > softStart {
			softRange := maxReach - softStart
			if softRange > mathEps {
				dist = softStart + softRange*(1.0-math.Exp(-(dist-softStart)/softRange))
			}
		}
	}
	dist = Clamp(dist, dMin, dMax)

	// Law of cosines for the upper-bone bend angle in the IK plane.
	cosA := Clamp((l1*l1+dist*dist-l2*l2)/(2.0*l1*dist), -1.0, 1.0)
	sinA := math.Sqrt(math.Max(0.0, 1.0-cosA*cosA))

	// Project pole hint orthogonal to target direction to define the bend plane.
	pole := def.PoleDir
	poleProj := pole.Sub(dir.Scale(pole.Dot(dir)))
	if poleProj.LenSq() <= 1e-8 {
		poleProj = l1Vec.Sub(dir.Scale(l1Vec.Dot(dir)))
	}
	if poleProj.LenSq() <= 1e-8 {
		fallback := Vec3{0, 1, 0}
		if math.Abs(dir.Dot(fallback)) > 0.9 {
			fallback = Vec3{1, 0, 0}
		}
		poleProj = fallback.Sub(dir.Scale(fallback.Dot(dir)))
	}
	bendDir := poleProj.Normalize()

	solvedP1 := p0.Add(dir.Scale(l1 * cosA)).Add(bendDir.Scale(l1 * sinA))
	solvedP2 := p0.Add(dir.Scale(dist))

	// Rotate upper bone toward solved mid-joint, update lower world position, then aim lower bone.
	deltaUpper := QuatFromTo(l1Vec, solvedP1.Sub(p0))
	solvedUpperRot := deltaUpper.Mul(origUpperRot).Normalize()
	inst.World[uIdx].Rot = solvedUpperRot

	lowerDef := &data.Bones[lIdx]
	lowerLocal := Transform3{Pos: inst.LocalPos[lIdx], Rot: inst.LocalRot[lIdx], Scale: inst.LocalScale[lIdx]}
	tmpLower := evalBoneWorld(inst.World[uIdx], lowerLocal, lowerDef.InheritRot, lowerDef.InheritScale)
	inst.World[lIdx] = tmpLower
	curEnd := inst.endPosWorld(lIdx, def.EndBone)
	deltaLower := QuatFromTo(curEnd.Sub(tmpLower.Pos), solvedP2.Sub(tmpLower.Pos))
	solvedLowerRot := deltaLower.Mul(tmpLower.Rot).Normalize()

	if mix < 1.0 {
		inst.World[uIdx].Rot = origUpperRot.Nlerp(solvedUpperRot, mix)
		inst.World[lIdx] = evalBoneWorld(inst.World[uIdx], lowerLocal, lowerDef.InheritRot, lowerDef.InheritScale)
		// Compute target lower rotation blended from the un-IK'd lower world rotation.
		inst.World[lIdx].Rot = origLowerRot.Nlerp(solvedLowerRot, mix)
	} else {
		inst.World[lIdx].Rot = solvedLowerRot
	}

	inst.propagateDescendants(uIdx, lIdx)
}

func (inst *SkeletonInstance) endPosWorld(lowerIdx, endIdx int) Vec3 {
	if endIdx >= 0 && endIdx < len(inst.World) {
		endDef := &inst.data.Bones[endIdx]
		endLocal := Transform3{Pos: inst.LocalPos[endIdx], Rot: inst.LocalRot[endIdx], Scale: inst.LocalScale[endIdx]}
		return evalBoneWorld(inst.World[lowerIdx], endLocal, endDef.InheritRot, endDef.InheritScale).Pos
	}
	return inst.World[lowerIdx].TransformPoint(Vec3{0, 0, inst.data.Bones[lowerIdx].Length})
}

func (inst *SkeletonInstance) solveLookAt(def *LookAtConstraintDef, target Vec3, mix float64) {
	bIdx := def.Bone
	if bIdx < 0 || bIdx >= len(inst.World) {
		return
	}
	toT := target.Sub(inst.World[bIdx].Pos)
	if toT.LenSq() <= 1e-10 {
		return
	}
	desiredW := toT.Normalize()
	localDir := inst.World[bIdx].Rot.Conjugate().RotateVec(desiredW)

	fwd := def.LocalForward.NormalizeOr(Vec3{0, 1, 0})
	up := def.LocalUp.NormalizeOr(Vec3{0, 0, 1})
	right := fwd.Cross(up).NormalizeOr(Vec3{1, 0, 0})
	up = right.Cross(fwd).NormalizeOr(Vec3{0, 0, 1})

	f := localDir.Dot(fwd)
	r := localDir.Dot(right)
	u := localDir.Dot(up)

	yaw := math.Atan2(r, f)
	pitch := math.Atan2(u, math.Hypot(f, r))

	if def.MaxYawDeg > 0 {
		maxYaw := def.MaxYawDeg * degToRad
		yaw = Clamp(yaw, -maxYaw, maxYaw)
	}
	if def.MaxPitchDeg > 0 {
		maxPitch := def.MaxPitchDeg * degToRad
		pitch = Clamp(pitch, -maxPitch, maxPitch)
	}

	deltaLocal := QuatFromAxisAngle(up, -yaw).Mul(QuatFromAxisAngle(right, pitch))
	blended := QuatIdentity().Nlerp(deltaLocal, mix)
	inst.World[bIdx].Rot = inst.World[bIdx].Rot.Mul(blended).Normalize()
	inst.propagateDescendants(bIdx, -1)
}

func (inst *SkeletonInstance) solveSpring(def *SpringConstraintDef, st *springBoneState, dt float64) {
	bIdx := def.Bone
	if bIdx < 0 || bIdx >= len(inst.World) {
		return
	}
	origin := inst.World[bIdx].Pos
	length := inst.data.Bones[bIdx].Length
	if length <= 1e-4 {
		length = 0.5
	}
	restDir := inst.World[bIdx].Rot.RotateVec(def.RestDir).NormalizeOr(Vec3{0, 0, 1})
	restTip := origin.Add(restDir.Scale(length))

	if !st.initialized {
		st.tipPos = restTip
		st.tipVel = Vec3{}
		st.initialized = true
		return
	}

	if dt > 0 {
		if dt > 0.1 {
			dt = 0.1
		}
		const maxSubDt = 1.0 / 120.0
		steps := int(math.Ceil(dt / maxSubDt))
		if steps < 1 {
			steps = 1
		}
		subDt := dt / float64(steps)
		maxAngle := def.MaxAngleDeg * degToRad
		windForce := inst.Wind.Scale(def.WindInfluence)
		extForce := def.Gravity.Add(windForce)

		for s := 0; s < steps; s++ {
			springF := restTip.Sub(st.tipPos).Scale(def.Stiffness)
			dampF := st.tipVel.Scale(def.Damping)
			accel := springF.Sub(dampF).Add(extForce)
			st.tipVel = st.tipVel.Add(accel.Scale(subDt))
			st.tipPos = st.tipPos.Add(st.tipVel.Scale(subDt))

			// Project tip back onto fixed bone length sphere.
			rel := st.tipPos.Sub(origin)
			dir := rel.NormalizeOr(restDir)

			// Enforce ergonomic max cone angle around rest direction.
			if maxAngle > 0 {
				dot := Clamp(restDir.Dot(dir), -1.0, 1.0)
				ang := math.Acos(dot)
				if ang > maxAngle {
					axis := restDir.Cross(dir).NormalizeOr(Vec3{1, 0, 0})
					dir = QuatFromAxisAngle(axis, maxAngle).RotateVec(restDir).Normalize()
					// Damp tangential velocity component on cone clamp to prevent chatter.
					st.tipVel = st.tipVel.Scale(0.5)
				}
			}

			newTip := origin.Add(dir.Scale(length))
			// Remove outward radial velocity along the bone segment.
			vDot := st.tipVel.Dot(dir)
			st.tipVel = st.tipVel.Sub(dir.Scale(vDot))
			st.tipPos = newTip
		}
	}

	finalDir := st.tipPos.Sub(origin).NormalizeOr(restDir)
	delta := QuatFromTo(restDir, finalDir)
	inst.World[bIdx].Rot = delta.Mul(inst.World[bIdx].Rot).Normalize()
	inst.propagateDescendants(bIdx, -1)
}

// propagateDescendants re-evaluates world transforms for all descendants of rootA (and optional rootB)
// without heap allocations. rootA and rootB themselves keep their solved world rotations.
func (inst *SkeletonInstance) propagateDescendants(rootA, rootB int) {
	dirty := inst.dirtyScratch
	for i := range dirty {
		dirty[i] = false
	}
	if rootA >= 0 && rootA < len(dirty) {
		dirty[rootA] = true
	}
	if rootB >= 0 && rootB < len(dirty) {
		dirty[rootB] = true
	}
	bones := inst.data.Bones
	for _, bi := range inst.data.BoneOrder {
		if bi == rootA || bi == rootB {
			continue
		}
		p := bones[bi].Parent
		if p < 0 || !dirty[p] {
			continue
		}
		local := Transform3{
			Pos:   inst.LocalPos[bi],
			Rot:   inst.LocalRot[bi],
			Scale: inst.LocalScale[bi],
		}
		inst.World[bi] = evalBoneWorld(inst.World[p], local, bones[bi].InheritRot, bones[bi].InheritScale)
		dirty[bi] = true
	}
}
