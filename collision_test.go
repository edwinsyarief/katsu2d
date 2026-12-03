package katsu2d

import (
	"math"
	"testing"

	"github.com/edwinsyarief/teishoku"
)

func TestCollisionCircleStaticPushOut(t *testing.T) {
	// Verify nil-safety.
	var nilSys *CollisionSystem
	nilSys.Update(nil, 0.016)
	if nilSys.ActiveCount() != 0 {
		t.Fatalf("expected nil ActiveCount() == 0")
	}

	w := teishoku.NewWorld(32)
	builder := teishoku.NewBuilder2[TransformComponent, ColliderComponent](w)

	// Static pillar at (100, 100), radius 20.
	pillar := builder.NewEntityWith(
		TransformComponent{Position: Point{X: 100, Y: 100}, Scale: Point{X: 1, Y: 1}},
		NewCircleCollider(20, WithColliderStatic()),
	)

	// Dynamic player at (125, 100), radius 15 -> overlaps pillar by 10px along +X.
	player := builder.NewEntityWith(
		TransformComponent{Position: Point{X: 125, Y: 100}, Scale: Point{X: 1, Y: 1}},
		NewCircleCollider(15, WithColliderDynamic()),
	)

	var hits []CollisionHit
	cs := NewCollisionSystem(
		WithCollisionCellSize(64),
		WithCollisionIterations(2),
		WithCollisionWorldBounds(NewRectangle(0, 0, 200, 200)),
		WithOnCollision(func(w *teishoku.World, hit CollisionHit) {
			hits = append(hits, hit)
		}),
	)
	cs.Initialize(w)
	cs.Update(w, 0.016)

	if cs.ActiveCount() != 2 {
		t.Fatalf("expected ActiveCount 2, got %d", cs.ActiveCount())
	}

	playerT := teishoku.GetComponent[TransformComponent](w, player)
	pillarT := teishoku.GetComponent[TransformComponent](w, pillar)

	// Static pillar must not move.
	if pillarT.Position.X != 100 || pillarT.Position.Y != 100 {
		t.Fatalf("static pillar moved to %+v", pillarT.Position)
	}
	// Dynamic player must be pushed out to X = 135, Y = 100.
	if math.Abs(playerT.Position.X-135) > 1e-6 || math.Abs(playerT.Position.Y-100) > 1e-6 {
		t.Fatalf("expected player pushed to (135, 100), got (%v, %v)", playerT.Position.X, playerT.Position.Y)
	}

	// Verify OnCollision fired exactly once with unit normal (+1, 0) pointing from B (pillar) to A (player).
	if len(hits) != 1 {
		t.Fatalf("expected 1 collision hit, got %d", len(hits))
	}
	h := hits[0]
	if h.EntityA != player || h.EntityB != pillar || h.IsTrigger {
		t.Fatalf("unexpected hit entities/trigger: %+v", h)
	}
	if math.Abs(h.Normal.X-1.0) > 1e-6 || math.Abs(h.Normal.Y) > 1e-6 || math.Abs(h.Depth-10.0) > 1e-6 {
		t.Fatalf("expected normal (1,0) depth 10, got normal=%+v depth=%v", h.Normal, h.Depth)
	}

	// Verify world-bounds clamping pushes player back inside [15..185].
	playerT.Position = Point{X: 198, Y: -10}
	cs.Update(w, 0.016)
	if math.Abs(playerT.Position.X-185) > 1e-6 || math.Abs(playerT.Position.Y-15) > 1e-6 {
		t.Fatalf("expected player clamped to (185, 15), got (%v, %v)", playerT.Position.X, playerT.Position.Y)
	}
}

func TestCollisionAABBAABBAndCircleAABB(t *testing.T) {
	w := teishoku.NewWorld(32)
	builder := teishoku.NewBuilder2[TransformComponent, ColliderComponent](w)

	// 1. AABB vs AABB: Static wall centered at (100, 100), size 40x40 (X=[80..120], Y=[80..120]).
	builder.NewEntityWith(
		TransformComponent{Position: Point{X: 100, Y: 100}},
		NewBoxCollider(40, 40, WithColliderStatic()),
	)
	// Dynamic crate centered at (125, 100), size 20x20 (X=[115..135]) -> overlaps X by 5px.
	crate := builder.NewEntityWith(
		TransformComponent{Position: Point{X: 125, Y: 100}},
		NewBoxCollider(20, 20, WithColliderDynamic()),
	)

	// 2. Circle vs AABB (outside center): Dynamic circle at (100, 126), radius 10 -> overlaps bottom edge Y=120 by 4px.
	ball := builder.NewEntityWith(
		TransformComponent{Position: Point{X: 100, Y: 126}},
		NewCircleCollider(10, WithColliderDynamic()),
	)

	// 3. Circle vs AABB (center inside box): Dynamic circle at (83, 100), radius 6 -> nearest face is left X=80, push to X=74.
	insideBall := builder.NewEntityWith(
		TransformComponent{Position: Point{X: 83, Y: 100}},
		NewCircleCollider(6, WithColliderDynamic()),
	)

	// 4. Dynamic AABB vs Static Circle at (300, 100), radius 20.
	builder.NewEntityWith(
		TransformComponent{Position: Point{X: 300, Y: 100}},
		NewCircleCollider(20, WithColliderStatic()),
	)
	// Dynamic box at (326, 100), size 20x20 (left edge at 316, circle right edge at 320 -> overlaps by 4px).
	boxVsCircle := builder.NewEntityWith(
		TransformComponent{Position: Point{X: 326, Y: 100}},
		NewBoxCollider(20, 20, WithColliderDynamic()),
	)

	cs := NewCollisionSystem(WithCollisionIterations(2))
	cs.Initialize(w)
	cs.Update(w, 0.016)

	crateT := teishoku.GetComponent[TransformComponent](w, crate)
	if math.Abs(crateT.Position.X-130) > 1e-6 || math.Abs(crateT.Position.Y-100) > 1e-6 {
		t.Fatalf("expected AABB crate pushed to (130, 100), got (%v, %v)", crateT.Position.X, crateT.Position.Y)
	}

	ballT := teishoku.GetComponent[TransformComponent](w, ball)
	if math.Abs(ballT.Position.X-100) > 1e-6 || math.Abs(ballT.Position.Y-130) > 1e-6 {
		t.Fatalf("expected circle pushed below box to (100, 130), got (%v, %v)", ballT.Position.X, ballT.Position.Y)
	}

	insideBallT := teishoku.GetComponent[TransformComponent](w, insideBall)
	if math.Abs(insideBallT.Position.X-74) > 1e-6 || math.Abs(insideBallT.Position.Y-100) > 1e-6 {
		t.Fatalf("expected embedded circle pushed out left face to (74, 100), got (%v, %v)", insideBallT.Position.X, insideBallT.Position.Y)
	}

	boxVsCircleT := teishoku.GetComponent[TransformComponent](w, boxVsCircle)
	if math.Abs(boxVsCircleT.Position.X-330) > 1e-6 || math.Abs(boxVsCircleT.Position.Y-100) > 1e-6 {
		t.Fatalf("expected dynamic box pushed off static circle to (330, 100), got (%v, %v)", boxVsCircleT.Position.X, boxVsCircleT.Position.Y)
	}
}

func TestCollisionDynamicDynamicMassSplit(t *testing.T) {
	w := teishoku.NewWorld(32)
	builder := teishoku.NewBuilder2[TransformComponent, ColliderComponent](w)

	// Light body (mass 1.0) at (100, 100), radius 10.
	light := builder.NewEntityWith(
		TransformComponent{Position: Point{X: 100, Y: 100}},
		NewCircleCollider(10, WithColliderDynamic(), WithColliderMass(1.0)),
	)
	// Heavy body (mass 3.0) at (112, 100), radius 10 -> overlap is 8px.
	// invMass_light = 1.0, invMass_heavy = 1/3 -> light moves -6px (75%), heavy moves +2px (25%).
	heavy := builder.NewEntityWith(
		TransformComponent{Position: Point{X: 112, Y: 100}},
		NewCircleCollider(10, WithColliderDynamic(), WithColliderMass(3.0)),
	)

	cs := NewCollisionSystem(WithCollisionIterations(2))
	cs.Initialize(w)
	cs.Update(w, 0.016)

	lightT := teishoku.GetComponent[TransformComponent](w, light)
	heavyT := teishoku.GetComponent[TransformComponent](w, heavy)

	if math.Abs(lightT.Position.X-94.0) > 1e-6 || math.Abs(lightT.Position.Y-100.0) > 1e-6 {
		t.Fatalf("expected light body at (94, 100), got (%v, %v)", lightT.Position.X, lightT.Position.Y)
	}
	if math.Abs(heavyT.Position.X-114.0) > 1e-6 || math.Abs(heavyT.Position.Y-100.0) > 1e-6 {
		t.Fatalf("expected heavy body at (114, 100), got (%v, %v)", heavyT.Position.X, heavyT.Position.Y)
	}
}

func TestCollisionLayersAndTriggerCallbacks(t *testing.T) {
	const (
		layerPlayer  uint32 = 1 << 0
		layerEnemy   uint32 = 1 << 1
		layerPickup  uint32 = 1 << 2
		layerGhost   uint32 = 1 << 3
	)

	w := teishoku.NewWorld(32)
	builder := teishoku.NewBuilder2[TransformComponent, ColliderComponent](w)

	// Player on layerPlayer interacts with Enemy & Pickup (NOT Ghost).
	player := builder.NewEntityWith(
		TransformComponent{Position: Point{X: 100, Y: 100}},
		NewCircleCollider(16,
			WithColliderDynamic(),
			WithColliderLayer(layerPlayer),
			WithColliderMask(layerEnemy|layerPickup),
		),
	)

	// Ghost static wall overlapping player on layerGhost -> must NOT push or fire callback!
	builder.NewEntityWith(
		TransformComponent{Position: Point{X: 105, Y: 100}},
		NewCircleCollider(16,
			WithColliderStatic(),
			WithColliderLayer(layerGhost),
			WithColliderMask(layerGhost),
		),
	)

	// Pickup trigger overlapping player -> must fire OnTrigger ONCE without pushing player!
	pickup := builder.NewEntityWith(
		TransformComponent{Position: Point{X: 108, Y: 100}},
		NewCircleCollider(16,
			WithColliderTrigger(),
			WithColliderLayer(layerPickup),
			WithColliderMask(layerPlayer),
		),
	)

	// Disabled solid obstacle overlapping player -> must be completely ignored!
	builder.NewEntityWith(
		TransformComponent{Position: Point{X: 102, Y: 100}},
		NewCircleCollider(16,
			WithColliderStatic(),
			WithColliderLayer(layerEnemy),
			WithColliderMask(layerPlayer),
			WithColliderEnabled(false),
		),
	)

	var solidHits, triggerHits []CollisionHit
	cs := NewCollisionSystem(
		WithCollisionIterations(3),
		WithOnCollision(func(w *teishoku.World, hit CollisionHit) {
			solidHits = append(solidHits, hit)
		}),
		WithOnTrigger(func(w *teishoku.World, hit CollisionHit) {
			triggerHits = append(triggerHits, hit)
		}),
	)
	cs.Initialize(w)
	cs.Update(w, 0.016)

	// Player should not have moved at all (ghost ignored, disabled ignored, trigger does not push).
	playerT := teishoku.GetComponent[TransformComponent](w, player)
	if playerT.Position.X != 100 || playerT.Position.Y != 100 {
		t.Fatalf("expected player unmoved at (100, 100), got (%v, %v)", playerT.Position.X, playerT.Position.Y)
	}
	if len(solidHits) != 0 {
		t.Fatalf("expected 0 solid hits, got %d", len(solidHits))
	}
	if len(triggerHits) != 1 {
		t.Fatalf("expected exactly 1 trigger hit across 3 iterations, got %d", len(triggerHits))
	}
	th := triggerHits[0]
	if !th.IsTrigger || !((th.EntityA == player && th.EntityB == pickup) || (th.EntityA == pickup && th.EntityB == player)) {
		t.Fatalf("unexpected trigger hit: %+v", th)
	}
}

func TestCollisionSpatialQueriesAndResolveCircle(t *testing.T) {
	const (
		layerWorld uint32 = 1 << 0
		layerItem  uint32 = 1 << 1
	)

	w := teishoku.NewWorld(32)
	builder := teishoku.NewBuilder2[TransformComponent, ColliderComponent](w)

	// Large multi-cell static box spanning multiple 32px cells (X=[50..150], Y=[50..150]).
	bigBox := builder.NewEntityWith(
		TransformComponent{Position: Point{X: 100, Y: 100}},
		NewBoxCollider(100, 100, WithColliderStatic(), WithColliderLayer(layerWorld)),
	)
	// Static circle at (240, 100), radius 20 on layerWorld.
	tree := builder.NewEntityWith(
		TransformComponent{Position: Point{X: 240, Y: 100}},
		NewCircleCollider(20, WithColliderStatic(), WithColliderLayer(layerWorld)),
	)
	// Trigger item at (240, 100), radius 30 on layerItem.
	item := builder.NewEntityWith(
		TransformComponent{Position: Point{X: 240, Y: 100}},
		NewCircleCollider(30, WithColliderTrigger(), WithColliderLayer(layerItem)),
	)

	cs := NewCollisionSystem(
		WithCollisionCellSize(32),
		WithCollisionWorldBounds(NewRectangle(0, 0, 400, 400)),
	)
	cs.Initialize(w)
	cs.Update(w, 0.016)

	var buf []teishoku.Entity

	// QueryPoint inside bigBox.
	got := cs.QueryPoint(V(110, 110), layerWorld, buf[:0])
	if len(got) != 1 || got[0] != bigBox {
		t.Fatalf("QueryPoint expected [bigBox], got %v", got)
	}

	// QueryPoint filtering by layerItem.
	got = cs.QueryPoint(V(240, 100), layerItem, buf[:0])
	if len(got) != 1 || got[0] != item {
		t.Fatalf("QueryPoint(layerItem) expected [item], got %v", got)
	}

	// QueryCircle spanning multiple cells of bigBox must return bigBox ONCE (no duplicates!).
	got = cs.QueryCircle(V(100, 100), 80, layerWorld, buf[:0])
	if len(got) != 1 || got[0] != bigBox {
		t.Fatalf("QueryCircle multi-cell expected deduplicated [bigBox], got %v", got)
	}

	// QueryAABB hitting both bigBox and tree.
	got = cs.QueryAABB(NewRectangle(120, 80, 230, 120), layerWorld, buf[:0])
	if len(got) != 2 {
		t.Fatalf("QueryAABB expected 2 entities (bigBox, tree), got %d: %v", len(got), got)
	}

	// ResolveCircle pushes probe out of static tree (ignores trigger item) cleanly.
	resolved := cs.ResolveCircle(V(252, 100), 12, DefaultColliderMask)
	// Tree is at (240, 100) radius 20; probe radius 12 -> pushed to X = 272.
	if math.Abs(resolved.X-272) > 1e-6 || math.Abs(resolved.Y-100) > 1e-6 {
		t.Fatalf("ResolveCircle expected (272, 100), got (%v, %v)", resolved.X, resolved.Y)
	}
	_ = tree
}

func BenchmarkCollisionSystemUpdate(b *testing.B) {
	w := teishoku.NewWorld(512)
	builder := teishoku.NewBuilder2[TransformComponent, ColliderComponent](w)

	// 250 static colliders (mixed circles & boxes) arranged across a 1600x1200 arena.
	for i := 0; i < 250; i++ {
		col := i % 20
		row := i / 20
		x := 64.0 + float64(col)*76.0
		y := 64.0 + float64(row)*84.0
		tr := TransformComponent{Position: Point{X: x, Y: y}, Scale: Point{X: 1, Y: 1}}
		if i%3 == 0 {
			builder.NewEntityWith(tr, NewBoxCollider(28, 28, WithColliderStatic()))
		} else {
			builder.NewEntityWith(tr, NewCircleCollider(16, WithColliderStatic()))
		}
	}

	// 16 dynamic colliders moving through the arena, some overlapping static obstacles.
	dynEnts := make([]teishoku.Entity, 16)
	basePos := make([]Point, 16)
	for i := 0; i < 16; i++ {
		x := 100.0 + float64(i%4)*320.0
		y := 100.0 + float64(i/4)*240.0
		basePos[i] = Point{X: x, Y: y}
		dynEnts[i] = builder.NewEntityWith(
			TransformComponent{Position: basePos[i], Scale: Point{X: 1, Y: 1}},
			NewCircleCollider(14, WithColliderDynamic()),
		)
	}

	var hitCount int
	cs := NewCollisionSystem(
		WithCollisionCellSize(64),
		WithCollisionIterations(2),
		WithCollisionWorldBounds(NewRectangle(0, 0, 1600, 1200)),
		WithOnCollision(func(w *teishoku.World, hit CollisionHit) {
			hitCount++
		}),
	)
	cs.Initialize(w)

	// Warm up capacities once before timing.
	cs.Update(w, 0.016)

	transBuilder := teishoku.NewBuilder[TransformComponent](w)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Nudge dynamic actors slightly into nearby obstacles to exercise resolution every frame.
		for j, ent := range dynEnts {
			tr := transBuilder.Get(ent)
			tr.Position.X = basePos[j].X + float64((i+j)%5)
			tr.Position.Y = basePos[j].Y
		}
		cs.Update(w, 0.016)
	}
	_ = hitCount
}
