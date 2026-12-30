package skel

import (
	"math"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
)

func buildTestHumanoidRig(t *testing.T, tex *ebiten.Image) *SkeletonData {
	t.Helper()
	b := NewSkeletonBuilder()
	b.AddBone("root", "", Vec3{0, 0, 0}, QuatIdentity(), 0.0)
	b.AddBone("pelvis", "root", Vec3{0, 0, 0.90}, QuatIdentity(), 0.15)
	b.AddBone("spine", "pelvis", Vec3{0, 0, 0.15}, QuatIdentity(), 0.22)
	b.AddBone("chest", "spine", Vec3{0, 0, 0.22}, QuatIdentity(), 0.25)
	b.AddBone("neck", "chest", Vec3{0, 0, 0.25}, QuatIdentity(), 0.10)
	b.AddBone("head", "neck", Vec3{0, 0, 0.10}, QuatIdentity(), 0.22)
	b.AddBone("backpack", "chest", Vec3{0, -0.18, 0.10}, QuatIdentity(), 0.30)
	b.AddBone("coat_tail", "pelvis", Vec3{0, -0.12, 0.0}, QuatFromAxisAngle(Vec3{1, 0, 0}, math.Pi), 0.28)

	// Arms hang downward along -Z from shoulder offsets (+X right, -X left).
	downRot := QuatFromAxisAngle(Vec3{1, 0, 0}, math.Pi)
	b.AddBone("arm_upper_r", "chest", Vec3{0.20, 0, 0.22}, downRot, 0.28)
	b.AddBone("arm_lower_r", "arm_upper_r", Vec3{0, 0, 0.28}, QuatIdentity(), 0.26)
	b.AddBone("hand_r", "arm_lower_r", Vec3{0, 0, 0.26}, QuatIdentity(), 0.10)

	b.AddBone("arm_upper_l", "chest", Vec3{-0.20, 0, 0.22}, downRot, 0.28)
	b.AddBone("arm_lower_l", "arm_upper_l", Vec3{0, 0, 0.28}, QuatIdentity(), 0.26)
	b.AddBone("hand_l", "arm_lower_l", Vec3{0, 0, 0.26}, QuatIdentity(), 0.10)

	// Legs hang downward from pelvis.
	b.AddBone("leg_upper_r", "pelvis", Vec3{0.10, 0, 0}, downRot, 0.42)
	b.AddBone("leg_lower_r", "leg_upper_r", Vec3{0, 0, 0.42}, QuatIdentity(), 0.42)
	b.AddBone("foot_r", "leg_lower_r", Vec3{0, 0, 0.42}, QuatIdentity(), 0.12)

	b.AddBone("leg_upper_l", "pelvis", Vec3{-0.10, 0, 0}, downRot, 0.42)
	b.AddBone("leg_lower_l", "leg_upper_l", Vec3{0, 0, 0.42}, QuatIdentity(), 0.42)
	b.AddBone("foot_l", "leg_lower_l", Vec3{0, 0, 0.42}, QuatIdentity(), 0.12)

	b.AddSlot("backpack_slot", "backpack", 0, 0)
	b.AddSlot("torso_slot", "chest", 1, 0)
	b.AddSlot("head_slot", "head", 2, 0)
	b.AddSlot("arm_l_slot", "arm_upper_l", 3, 0)
	b.AddSlot("arm_r_slot", "arm_upper_r", 4, 0)
	b.AddSlot("leg_l_slot", "leg_upper_l", 5, 0)
	b.AddSlot("leg_r_slot", "leg_upper_r", 6, 0)
	b.AddSlot("coat_slot", "coat_tail", 7, 0)

	b.AddIK("ik_arm_r", "arm_upper_r", "arm_lower_r", "hand_r", "", Vec3{0.20, 0.30, 1.0}, Vec3{0, -1, 0}, 0, 0.08)
	b.AddIK("ik_leg_r", "leg_upper_r", "leg_lower_r", "foot_r", "", Vec3{0.10, 0.0, 0.05}, Vec3{0, 1, 0}, 0, 0.08)
	b.AddLookAt("look_head", "head", "", Vec3{0, 2, 1.6}, Vec3{0, 1, 0}, Vec3{0, 0, 1}, 60, 35, 0)
	b.AddSpring("spring_pack", "backpack", 90, 10, Vec3{0, 0, -2.0}, 0.25, 22)
	b.AddSpring("spring_coat", "coat_tail", 65, 8, Vec3{0, 0, -3.5}, 0.55, 32)

	if tex != nil {
		// Attach 8 skinned meshes (validating BuildSubdividedLimbMesh2D, BuildDeformablePatchMesh2D, BuildRigidQuadMesh2D).
		dataTmp, err := b.Build()
		if err != nil {
			t.Fatalf("prelim build failed: %v", err)
		}
		proj := CameraProj{YawDeg: 180, ElevDeg: 38, PixelsPerUnit: 58.8}
		proj2D := func(name string) [2]float64 {
			bi := dataTmp.BoneIndex(name)
			sx, sy, _ := proj.Project(dataTmp.BindWorld[bi].Pos)
			return [2]float64{sx, sy}
		}
		b.SetSkinBindProj("default", proj)
		b.Attach("default", "arm_r_slot", NewAttachment("arm_r",
			BuildSubdividedLimbMesh2D(tex, 0, 0, 16, 32,
				proj2D("arm_upper_r"), proj2D("arm_lower_r"), proj2D("hand_r"),
				4, 3.5, 3,
				dataTmp.BoneIndex("arm_upper_r"), dataTmp.BoneIndex("arm_lower_r"),
				2, 8)))
		b.Attach("default", "arm_l_slot", NewAttachment("arm_l",
			BuildSubdividedLimbMesh2D(tex, 16, 0, 32, 32,
				proj2D("arm_upper_l"), proj2D("arm_lower_l"), proj2D("hand_l"),
				4, 3.5, 3,
				dataTmp.BoneIndex("arm_upper_l"), dataTmp.BoneIndex("arm_lower_l"),
				2, 8)))
		b.Attach("default", "leg_r_slot", NewAttachment("leg_r",
			BuildSubdividedLimbMesh2D(tex, 0, 32, 16, 64,
				proj2D("leg_upper_r"), proj2D("leg_lower_r"), proj2D("foot_r"),
				5, 4.5, 4,
				dataTmp.BoneIndex("leg_upper_r"), dataTmp.BoneIndex("leg_lower_r"),
				2, 8)))
		b.Attach("default", "leg_l_slot", NewAttachment("leg_l",
			BuildSubdividedLimbMesh2D(tex, 16, 32, 32, 64,
				proj2D("leg_upper_l"), proj2D("leg_lower_l"), proj2D("foot_l"),
				5, 4.5, 4,
				dataTmp.BoneIndex("leg_upper_l"), dataTmp.BoneIndex("leg_lower_l"),
				2, 8)))
		hp := proj2D("pelvis")
		hc := proj2D("chest")
		b.Attach("default", "torso_slot", NewAttachment("torso",
			BuildDeformablePatchMesh2D(tex, 32, 0, 64, 32,
				[2]float64{hc[0] - 10, hc[1] - 6},
				[2]float64{hp[0] + 10, hp[1] + 4},
				dataTmp.BoneIndex("pelvis"), dataTmp.BoneIndex("chest"),
				3, 6)))
		hd := proj2D("head")
		b.Attach("default", "head_slot", NewAttachment("head",
			BuildRigidQuadMesh2D(tex, 32, 32, 48, 48, hd[0]-8, hd[1]-14, 16, 16, dataTmp.BoneIndex("head"))))
		bp := proj2D("backpack")
		b.Attach("default", "backpack_slot", NewAttachment("backpack",
			BuildRigidQuadMesh2D(tex, 48, 32, 64, 52, bp[0]-8, bp[1]-12, 16, 20, dataTmp.BoneIndex("backpack"))))
		ct := proj2D("coat_tail")
		b.Attach("default", "coat_slot", NewAttachment("coat",
			BuildDeformablePatchMesh2D(tex, 32, 48, 56, 64,
				[2]float64{ct[0] - 10, ct[1]},
				[2]float64{ct[0] + 10, ct[1] + 16},
				dataTmp.BoneIndex("coat_tail"), dataTmp.BoneIndex("pelvis"),
				2, 4)))
	}

	data, err := b.Build()
	if err != nil {
		t.Fatalf("build humanoid rig failed: %v", err)
	}
	return data
}

func slotDrawIndex(inst *SkeletonInstance, name string) int {
	si := inst.SlotIndex(name)
	for pos, item := range inst.SortedSlots {
		if item.slotIdx == si {
			return pos
		}
	}
	return -1
}

func TestSkeletonFKAnd25DProjection(t *testing.T) {
	data := buildTestHumanoidRig(t, nil)
	inst := NewSkeletonInstance(data)

	// Verify InvBindWorld * BindWorld == Identity on every bone.
	for i := range data.Bones {
		prod := data.InvBindWorld[i].Mul(data.BindWorld[i])
		if prod.Pos.Len() > 1e-6 {
			t.Fatalf("bone %s inverse bind pos error: %+v", data.Bones[i].Name, prod.Pos)
		}
		if math.Abs(math.Abs(prod.Rot.W)-1.0) > 1e-6 {
			t.Fatalf("bone %s inverse bind rot error: %+v", data.Bones[i].Name, prod.Rot)
		}
	}

	// Facing East (270°): right arm (+X local) closer to camera than torso, left arm behind torso.
	inst.UpdateWorldPose(CameraProj{YawDeg: 270, ElevDeg: 38, PixelsPerUnit: 58.8}, 0)
	if slotDrawIndex(inst, "arm_r_slot") <= slotDrawIndex(inst, "torso_slot") {
		t.Fatalf("facing E: expected arm_r in front of torso (r=%d, torso=%d)",
			slotDrawIndex(inst, "arm_r_slot"), slotDrawIndex(inst, "torso_slot"))
	}
	if slotDrawIndex(inst, "arm_l_slot") >= slotDrawIndex(inst, "torso_slot") {
		t.Fatalf("facing E: expected arm_l behind torso (l=%d, torso=%d)",
			slotDrawIndex(inst, "arm_l_slot"), slotDrawIndex(inst, "torso_slot"))
	}

	// Facing North (0°): backpack (-Y local) closer to camera than torso.
	inst.UpdateWorldPose(CameraProj{YawDeg: 0, ElevDeg: 38, PixelsPerUnit: 58.8}, 0)
	if slotDrawIndex(inst, "backpack_slot") <= slotDrawIndex(inst, "torso_slot") {
		t.Fatalf("facing N: expected backpack in front of torso (pack=%d, torso=%d)",
			slotDrawIndex(inst, "backpack_slot"), slotDrawIndex(inst, "torso_slot"))
	}

	// Facing South (180°): torso closer to camera than backpack.
	inst.UpdateWorldPose(CameraProj{YawDeg: 180, ElevDeg: 38, PixelsPerUnit: 58.8}, 0)
	if slotDrawIndex(inst, "torso_slot") <= slotDrawIndex(inst, "backpack_slot") {
		t.Fatalf("facing S: expected torso in front of backpack (torso=%d, pack=%d)",
			slotDrawIndex(inst, "torso_slot"), slotDrawIndex(inst, "backpack_slot"))
	}

	// Check Direction8 mapping across key angles.
	dir, yaw, flip := Direction8(0)
	if dir != "dir_e" || yaw != 270 || flip {
		t.Fatalf("Direction8(0) = (%s, %.0f, %v), want (dir_e, 270, false)", dir, yaw, flip)
	}
	dir, yaw, flip = Direction8(math.Pi)
	if dir != "dir_e" || yaw != 270 || !flip {
		t.Fatalf("Direction8(pi) = (%s, %.0f, %v), want (dir_e, 270, true)", dir, yaw, flip)
	}
	dir, yaw, flip = Direction8(math.Pi * 0.5)
	if dir != "dir_s" || yaw != 180 || flip {
		t.Fatalf("Direction8(pi/2) = (%s, %.0f, %v), want (dir_s, 180, false)", dir, yaw, flip)
	}
	dir, yaw, flip = Direction8(-math.Pi * 0.5)
	if dir != "dir_n" || yaw != 0 || flip {
		t.Fatalf("Direction8(-pi/2) = (%s, %.0f, %v), want (dir_n, 0, false)", dir, yaw, flip)
	}
	// Verify SocketWorld2D reports sensible head pixel height above root.
	_, hy, _, _ := inst.SocketWorld2D("head", 100, 200)
	if hy >= 150 {
		t.Fatalf("expected head Y well above root Y=200, got %.2f", hy)
	}
}

func TestSkinnedMeshDeformationSmoothness(t *testing.T) {
	tex := ebiten.NewImage(64, 64)
	defer tex.Deallocate()

	b := NewSkeletonBuilder()
	b.AddBone("root", "", Vec3{0, 0, 0}, QuatIdentity(), 0)
	b.AddBone("upper", "root", Vec3{0, 0, 1.0}, QuatFromAxisAngle(Vec3{1, 0, 0}, math.Pi), 0.5)
	b.AddBone("lower", "upper", Vec3{0, 0, 0.5}, QuatIdentity(), 0.5)
	b.AddSlot("arm", "upper", 0, 0)
	b.AddSlot("patch", "root", 1, 0)
	tmp, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}

	proj := CameraProj{YawDeg: 270, ElevDeg: 0, PixelsPerUnit: 100} // Pure side-view: arm hangs vertical in 2D.
	p0x, p0y, _ := proj.Project(tmp.BindWorld[1].Pos)
	p1x, p1y, _ := proj.Project(tmp.BindWorld[2].Pos)
	p2x, p2y, _ := proj.Project(tmp.BindWorld[2].TransformPoint(Vec3{0, 0, 0.5}))

	armMesh := BuildSubdividedLimbMesh2D(
		tex, 0, 0, 16, 48,
		[2]float64{p0x, p0y}, [2]float64{p1x, p1y}, [2]float64{p2x, p2y},
		8, 8, 6,
		1, 2,
		2, 10,
	)
	patchMesh := BuildDeformablePatchMesh2D(
		tex, 16, 0, 48, 48,
		[2]float64{-12, -120}, [2]float64{12, -40},
		1, 2, 3, 6,
	)
	if err := armMesh.Validate(3); err != nil {
		t.Fatalf("arm mesh invalid: %v", err)
	}
	if err := patchMesh.Validate(3); err != nil {
		t.Fatalf("patch mesh invalid: %v", err)
	}

	b.SetSkinBindProj("default", proj)
	b.Attach("default", "arm", NewAttachment("arm", armMesh))
	b.Attach("default", "patch", NewAttachment("patch", patchMesh))
	data, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	inst := NewSkeletonInstance(data)

	// Test bending elbow across 0°, 45°, 90°, and 115°.
	var capturedVerts []ebiten.Vertex
	for _, deg := range []float64{0, 45, 90, 115} {
		inst.ResetToBindPose()
		// Bend elbow forward in character plane (+Y) by rotating around local -X (since bone points along -Z).
		inst.LocalRot[2] = QuatFromAxisAngle(Vec3{0, 1, 0}, -deg*degToRad)
		inst.UpdateWorldPose(proj, 0)

		capturedVerts = capturedVerts[:0]
		DeformAndSubmit(inst, 0, 0, 1, [4]float32{1, 1, 1, 1}, func(verts []ebiten.Vertex, inds []uint16, _ *ebiten.Image) {
			capturedVerts = append(capturedVerts, verts...)
		})

		armVerts := capturedVerts[:len(armMesh.Vertices)]
		for i, v := range armVerts {
			if math.IsNaN(float64(v.DstX)) || math.IsNaN(float64(v.DstY)) ||
				math.IsInf(float64(v.DstX), 0) || math.IsInf(float64(v.DstY), 0) {
				t.Fatalf("deg=%.0f vertex %d is non-finite: (%f, %f)", deg, i, v.DstX, v.DstY)
			}
		}

		// Verify no collapsed zero-area degenerate triangles in the arm mesh.
		for ti := 0; ti < len(armMesh.Indices); ti += 3 {
			a := armVerts[armMesh.Indices[ti]]
			bv := armVerts[armMesh.Indices[ti+1]]
			c := armVerts[armMesh.Indices[ti+2]]
			area := math.Abs(float64((bv.DstX-a.DstX)*(c.DstY-a.DstY)-(c.DstX-a.DstX)*(bv.DstY-a.DstY))) * 0.5
			if area < 0.05 {
				t.Fatalf("deg=%.0f triangle %d collapsed (area=%.4f)", deg, ti/3, area)
			}
		}

		// At 90° bend, verify volume-preserving JointBulge prevents elbow cross-section pinch.
		if deg == 90 {
			midRow := (len(armVerts) / 3 / 2) * 3
			left := armVerts[midRow]
			right := armVerts[midRow+2]
			width := math.Hypot(float64(right.DstX-left.DstX), float64(right.DstY-left.DstY))
			if width < 12.5 {
				t.Fatalf("at 90 deg elbow bend expected preserved width >= 12.5px (rest=16px), got %.2fpx", width)
			}
		}
	}

	// Verify 3D vertex deformation mode (BindMode3D) also moves accurately under rotation.
	b3 := NewSkeletonBuilder()
	b3.AddBone("root", "", Vec3{0, 0, 0}, QuatIdentity(), 0)
	b3.AddBone("arm", "root", Vec3{0, 0, 1.0}, QuatIdentity(), 0.5)
	b3.AddSlot("s", "arm", 0, 0)
	m3 := &SkinnedMesh{
		Vertices: []MeshVertex{
			{BindPos: Vec3{0, 0, 1.5}, Mode: BindMode3D, Bones: [4]int16{1}, Weights: [4]float32{1}},
			{BindPos: Vec3{0.1, 0, 1.5}, Mode: BindMode3D, Bones: [4]int16{1}, Weights: [4]float32{1}},
			{BindPos: Vec3{0, 0.1, 1.2}, Mode: BindMode3D, Bones: [4]int16{1}, Weights: [4]float32{1}},
		},
		Indices: []uint16{0, 1, 2},
		Texture: tex,
	}
	b3.Attach("default", "s", NewAttachment("a3", m3))
	d3, err := b3.Build()
	if err != nil {
		t.Fatal(err)
	}
	i3 := NewSkeletonInstance(d3)
	i3.LocalRot[1] = QuatFromAxisAngle(Vec3{0, 1, 0}, math.Pi*0.5) // Rotate arm tip from +Z to +X!
	i3.UpdateWorldPose(CameraProj{YawDeg: 0, ElevDeg: 0, PixelsPerUnit: 100}, 0)
	var v3 []ebiten.Vertex
	DeformAndSubmit(i3, 0, 0, 1, [4]float32{1, 1, 1, 1}, func(verts []ebiten.Vertex, _ []uint16, _ *ebiten.Image) {
		v3 = append(v3, verts...)
	})
	if math.Abs(float64(v3[0].DstX)-50.0) > 1.0 || math.Abs(float64(v3[0].DstY)-(-100.0)) > 1.0 {
		t.Fatalf("BindMode3D vertex rotated 90° got (%.2f, %.2f), want (50, -100)", v3[0].DstX, v3[0].DstY)
	}
}

func TestIK2BoneAndLookAtAndSpring(t *testing.T) {
	data := buildTestHumanoidRig(t, nil)
	inst := NewSkeletonInstance(data)
	proj := CameraProj{YawDeg: 270, ElevDeg: 38, PixelsPerUnit: 58.8}

	// 1. 2-Bone Analytical IK reach accuracy (arm_upper_r + arm_lower_r -> hand_r).
	target := Vec3{0.20, 0.30, 1.15}
	inst.SetIKTarget(0, target)
	inst.SetIKMix(0, 1.0, true)
	inst.UpdateWorldPose(proj, 0)
	handIdx := data.BoneIndex("hand_r")
	errDist := inst.World[handIdx].Pos.Sub(target).Len()
	if errDist > 0.025 {
		t.Fatalf("2-bone IK missed target by %.4f m (got %+v, want %+v)", errDist, inst.World[handIdx].Pos, target)
	}

	// 2. Soft-IK gracefully caps unreachable target without NaN or snapping past max reach.
	farTarget := Vec3{0.20, 2.0, 1.37}
	inst.SetIKTarget(0, farTarget)
	inst.UpdateWorldPose(proj, 0)
	upperIdx := data.BoneIndex("arm_upper_r")
	reach := inst.World[handIdx].Pos.Sub(inst.World[upperIdx].Pos).Len()
	if reach > 0.541 || math.IsNaN(reach) {
		t.Fatalf("soft-IK reach invalid: %.4f (max=0.54)", reach)
	}

	// 3. Look-At angular clamp: target straight behind (0, -5, 1.6) must clamp yaw to <= 60°.
	inst.SetIKMix(0, 0, false)
	inst.SetLookAtTarget(0, Vec3{0, -5, 1.6})
	inst.SetLookAtMix(0, 1.0, true)
	inst.UpdateWorldPose(proj, 0)
	headIdx := data.BoneIndex("head")
	fwd := inst.World[headIdx].Rot.RotateVec(Vec3{0, 1, 0}).Normalize()
	angDeg := math.Acos(Clamp(fwd.Dot(Vec3{0, 1, 0}), -1, 1)) * radToDeg
	if angDeg > 61.5 {
		t.Fatalf("LookAt exceeded MaxYawDeg=60: rotated %.2f°", angDeg)
	}

	// 4. Spring-Damper physics reacts to wind and settles smoothly without exploding.
	inst.SetLookAtMix(0, 0, false)
	inst.ResetSprings()
	inst.SetWind(Vec3{0, 12.0, 0})
	coatIdx := data.BoneIndex("coat_tail")
	inst.UpdateWorldPose(proj, 1.0/60.0) // Initializes rest tip.
	restTip := inst.World[coatIdx].TransformPoint(Vec3{0, 0, data.Bones[coatIdx].Length})
	for f := 0; f < 60; f++ {
		inst.UpdateWorldPose(proj, 1.0/60.0)
	}
	windTip := inst.World[coatIdx].TransformPoint(Vec3{0, 0, data.Bones[coatIdx].Length})
	disp := windTip.Sub(restTip).Len()
	if disp < 0.015 {
		t.Fatalf("spring bone barely reacted to wind: disp=%.4f", disp)
	}
	// Remove wind and let damping settle back near rest.
	inst.SetWind(Vec3{})
	for f := 0; f < 180; f++ {
		inst.UpdateWorldPose(proj, 1.0/60.0)
	}
	settledTip := inst.World[coatIdx].TransformPoint(Vec3{0, 0, data.Bones[coatIdx].Length})
	if math.IsNaN(settledTip.Len()) || settledTip.Sub(windTip).Len() < 0.01 {
		t.Fatalf("spring bone did not settle back smoothly: rest=%+v wind=%+v settled=%+v", restTip, windTip, settledTip)
	}
}

func TestAnimatorCrossfadeMaskAndEvents(t *testing.T) {
	data := buildTestHumanoidRig(t, nil)
	inst := NewSkeletonInstance(data)
	anim := NewAnimator(data)

	legIdx := data.BoneIndex("leg_upper_r")
	armIdx := data.BoneIndex("arm_upper_r")
	spineIdx := data.BoneIndex("spine")
	downRot := QuatFromAxisAngle(Vec3{1, 0, 0}, math.Pi)

	walkClip := NewAnimationClip("walk", 1.0, true, []BoneTrack{
		{
			BoneIndex: legIdx,
			RotKeys: []QuatKey{
				{Time: 0.0, Value: downRot.Mul(QuatFromAxisAngle(Vec3{1, 0, 0}, -0.4)), Curve: CurveSmoothStep},
				{Time: 0.5, Value: downRot.Mul(QuatFromAxisAngle(Vec3{1, 0, 0}, 0.4)), Curve: CurveSmoothStep},
				{Time: 1.0, Value: downRot.Mul(QuatFromAxisAngle(Vec3{1, 0, 0}, -0.4))},
			},
		},
		{
			BoneIndex: armIdx,
			RotKeys: []QuatKey{
				{Time: 0.0, Value: downRot, Curve: CurveLinear},
				{Time: 1.0, Value: downRot},
			},
		},
	}, []EventKey{
		{Time: 0.0, Name: "start"},
		{Time: 0.25, Name: "footstep_r"},
		{Time: 0.75, Name: "footstep_l"},
	})

	runClip := NewAnimationClip("run", 0.5, true, []BoneTrack{
		{
			BoneIndex: legIdx,
			RotKeys: []QuatKey{
				{Time: 0.0, Value: downRot.Mul(QuatFromAxisAngle(Vec3{1, 0, 0}, -0.9)), Curve: CurveLinear},
				{Time: 0.5, Value: downRot.Mul(QuatFromAxisAngle(Vec3{1, 0, 0}, 0.9))},
			},
		},
	}, nil)

	axeHold := NewAnimationClip("axe_hold", 1.0, true, []BoneTrack{
		{
			BoneIndex: armIdx,
			RotKeys: []QuatKey{
				{Time: 0.0, Value: downRot.Mul(QuatFromAxisAngle(Vec3{1, 0, 0}, 1.1))},
			},
		},
	}, nil)

	breathAdd := NewAnimationClip("breath", 1.0, true, []BoneTrack{
		{
			BoneIndex: spineIdx,
			PosKeys: []Vec3Key{
				{Time: 0.0, Value: Vec3{0, 0, 0.15}},
				{Time: 0.5, Value: Vec3{0, 0, 0.19}},
				{Time: 1.0, Value: Vec3{0, 0, 0.15}},
			},
		},
	}, nil)

	var fired []string
	anim.OnEvent = func(ev EventKey) {
		fired = append(fired, ev.Name)
	}

	// Layer 0: Walk, Layer 1: Masked Upper-Body Axe Hold, Layer 2: Additive Breathing.
	anim.Play(0, walkClip, 0)
	anim.SetLayerMask(1, NewBoneMask(armIdx))
	anim.Play(1, axeHold, 0)
	anim.SetLayerAdditive(2, true)
	anim.Play(2, breathAdd, 0)

	// Step through 1.3s in 0.1s ticks to verify t=0, mid-cycle, loop wrap-around, and loop-2 events.
	for i := 0; i < 13; i++ {
		anim.Update(inst, 0.1)
	}
	wantEvents := []string{"start", "footstep_r", "footstep_l", "start", "footstep_r"}
	if len(fired) != len(wantEvents) {
		t.Fatalf("events fired=%v, want %v", fired, wantEvents)
	}
	for i := range wantEvents {
		if fired[i] != wantEvents[i] {
			t.Fatalf("event[%d]=%s, want %s (all=%v)", i, fired[i], wantEvents[i], fired)
		}
	}

	// Confirm bone mask: right arm stayed raised by Layer 1 while leg moved via Layer 0.
	armDelta := 2.0 * math.Acos(Clamp(math.Abs(inst.LocalRot[armIdx].Dot(downRot)), -1, 1))
	if armDelta < 0.9 {
		t.Fatalf("expected masked upper-body layer to raise arm (>=0.9 rad), got %.2f", armDelta)
	}

	// Confirm smooth crossfade from walk -> run keeps leg pose strictly intermediate at mid-fade.
	anim.Play(0, runClip, 0.2)
	anim.Update(inst, 0.1) // 50% fade!
	midFadeRot := inst.LocalRot[legIdx]
	walkOnlyInst := NewSkeletonInstance(data)
	walkClip.SamplePose(anim.Layers[0].PrevTime, walkOnlyInst.LocalPos, walkOnlyInst.LocalRot, walkOnlyInst.LocalScale)
	runOnlyInst := NewSkeletonInstance(data)
	runClip.SamplePose(anim.Layers[0].CurrTime, runOnlyInst.LocalPos, runOnlyInst.LocalRot, runOnlyInst.LocalScale)
	distToWalk := math.Acos(Clamp(math.Abs(midFadeRot.Dot(walkOnlyInst.LocalRot[legIdx])), -1, 1))
	distToRun := math.Acos(Clamp(math.Abs(midFadeRot.Dot(runOnlyInst.LocalRot[legIdx])), -1, 1))
	if distToWalk <= 1e-4 || distToRun <= 1e-4 {
		t.Fatalf("crossfade snapped instead of blending (dWalk=%.4f, dRun=%.4f)", distToWalk, distToRun)
	}

	// Confirm additive breathing layer displaced spine Z above bind pose.
	anim.Layers[2].CurrTime = 0.5
	anim.Update(inst, 0)
	if inst.LocalPos[spineIdx].Z <= 0.17 {
		t.Fatalf("expected additive breathing to lift spine Z > 0.17, got %.4f", inst.LocalPos[spineIdx].Z)
	}
}

func TestSkeletonZeroAllocsHotPath(t *testing.T) {
	tex := ebiten.NewImage(64, 64)
	defer tex.Deallocate()
	data := buildTestHumanoidRig(t, tex)
	inst := NewSkeletonInstance(data)
	anim := NewAnimator(data)

	legIdx := data.BoneIndex("leg_upper_r")
	armIdx := data.BoneIndex("arm_upper_r")
	downRot := QuatFromAxisAngle(Vec3{1, 0, 0}, math.Pi)
	walk := NewAnimationClip("walk", 0.8, true, []BoneTrack{
		{BoneIndex: legIdx, RotKeys: []QuatKey{{Time: 0, Value: downRot}, {Time: 0.4, Value: downRot.Mul(QuatFromAxisAngle(Vec3{1, 0, 0}, 0.5))}, {Time: 0.8, Value: downRot}}},
		{BoneIndex: armIdx, RotKeys: []QuatKey{{Time: 0, Value: downRot}, {Time: 0.4, Value: downRot.Mul(QuatFromAxisAngle(Vec3{1, 0, 0}, -0.4))}, {Time: 0.8, Value: downRot}}},
	}, nil)
	anim.Play(0, walk, 0)
	inst.SetIKMix(0, 1.0, true)
	inst.SetIKMix(1, 1.0, true)
	inst.SetLookAtMix(0, 1.0, true)
	proj := CameraProj{YawDeg: 225, ElevDeg: 38, PixelsPerUnit: 58.8}

	var vertCount int
	submit := func(verts []ebiten.Vertex, inds []uint16, _ *ebiten.Image) {
		vertCount += len(verts) + len(inds)
	}

	// Warm up one frame so buffers settle.
	anim.Update(inst, 1.0/60.0)
	inst.UpdateWorldPose(proj, 1.0/60.0)
	DeformAndSubmit(inst, 320, 240, 1.0, [4]float32{1, 1, 1, 1}, submit)

	allocs := testing.AllocsPerRun(50, func() {
		anim.Update(inst, 1.0/60.0)
		inst.UpdateWorldPose(proj, 1.0/60.0)
		DeformAndSubmit(inst, 320, 240, 1.0, [4]float32{1, 1, 1, 1}, submit)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/run on hot path, got %.2f (vertCount=%d)", allocs, vertCount)
	}
}

func BenchmarkSkeletonUpdateAndDeform(b *testing.B) {
	tex := ebiten.NewImage(64, 64)
	defer tex.Deallocate()
	t := &testing.T{}
	data := buildTestHumanoidRig(t, tex)
	inst := NewSkeletonInstance(data)
	anim := NewAnimator(data)

	legIdx := data.BoneIndex("leg_upper_r")
	armIdx := data.BoneIndex("arm_upper_r")
	spineIdx := data.BoneIndex("spine")
	downRot := QuatFromAxisAngle(Vec3{1, 0, 0}, math.Pi)

	walk := NewAnimationClip("walk", 0.8, true, []BoneTrack{
		{BoneIndex: legIdx, RotKeys: []QuatKey{{Time: 0, Value: downRot}, {Time: 0.4, Value: downRot.Mul(QuatFromAxisAngle(Vec3{1, 0, 0}, 0.5))}, {Time: 0.8, Value: downRot}}},
		{BoneIndex: armIdx, RotKeys: []QuatKey{{Time: 0, Value: downRot}, {Time: 0.4, Value: downRot.Mul(QuatFromAxisAngle(Vec3{1, 0, 0}, -0.4))}, {Time: 0.8, Value: downRot}}},
	}, nil)
	breath := NewAnimationClip("breath", 2.0, true, []BoneTrack{
		{BoneIndex: spineIdx, PosKeys: []Vec3Key{{Time: 0, Value: Vec3{0, 0, 0.15}}, {Time: 1.0, Value: Vec3{0, 0, 0.17}}, {Time: 2.0, Value: Vec3{0, 0, 0.15}}}},
	}, nil)
	anim.Play(0, walk, 0)
	anim.SetLayerAdditive(1, true)
	anim.Play(1, breath, 0)

	inst.SetIKMix(0, 1.0, true)
	inst.SetIKMix(1, 1.0, true)
	inst.SetLookAtMix(0, 1.0, true)
	inst.SetWind(Vec3{2.5, 1.0, 0})
	proj := CameraProj{YawDeg: 225, ElevDeg: 38, PixelsPerUnit: 58.8}

	submit := func(_ []ebiten.Vertex, _ []uint16, _ *ebiten.Image) {}

	// Warm up once.
	anim.Update(inst, 1.0/60.0)
	inst.UpdateWorldPose(proj, 1.0/60.0)
	DeformAndSubmit(inst, 320, 240, 1.0, [4]float32{1, 1, 1, 1}, submit)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		anim.Update(inst, 1.0/60.0)
		inst.UpdateWorldPose(proj, 1.0/60.0)
		DeformAndSubmit(inst, 320, 240, 1.0, [4]float32{1, 1, 1, 1}, submit)
	}
}
