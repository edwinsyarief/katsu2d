package katsu2d

import (
	"math"

	"github.com/edwinsyarief/teishoku"
)

const (
	defaultCollisionCellSize   = 64.0
	defaultCollisionIterations = 2
	collisionBucketCount       = 8192 // power of two for bitmask indexing
	collisionBucketMask        = collisionBucketCount - 1
	emptySpatialBucket   int32 = -1
	initialReportedCap         = 2048 // power of two open-addressed pair-set capacity
)

// CollisionSystemOption configures a CollisionSystem during construction.
type CollisionSystemOption func(*CollisionSystem)

// WithCollisionCellSize sets the spatial hash grid cell size in world pixels (default 64.0).
func WithCollisionCellSize(size float64) CollisionSystemOption {
	return func(s *CollisionSystem) {
		if size < 1.0 {
			size = 1.0
		}
		s.cellSize = size
		s.invCellSize = 1.0 / size
	}
}

// WithCollisionIterations sets the number of positional solver passes per frame (default 2).
func WithCollisionIterations(iters int) CollisionSystemOption {
	return func(s *CollisionSystem) {
		if iters < 1 {
			iters = 1
		}
		s.iterations = iters
	}
}

// WithCollisionWorldBounds sets optional axis-aligned world bounds that clamp dynamic bodies.
func WithCollisionWorldBounds(bounds Rectangle) CollisionSystemOption {
	return func(s *CollisionSystem) {
		s.SetWorldBounds(bounds)
	}
}

// WithOnCollision registers a callback invoked once per colliding solid pair per frame.
func WithOnCollision(fn func(w *teishoku.World, hit CollisionHit)) CollisionSystemOption {
	return func(s *CollisionSystem) {
		s.onCollision = fn
	}
}

// WithOnTrigger registers a callback invoked once per overlapping trigger pair per frame.
func WithOnTrigger(fn func(w *teishoku.World, hit CollisionHit)) CollisionSystemOption {
	return func(s *CollisionSystem) {
		s.onTrigger = fn
	}
}

type colliderEntry struct {
	entity      teishoku.Entity
	shape       ColliderShape
	bodyType    ColliderBodyType
	cx, cy      float64
	offX, offY  float64
	radius      float64
	halfW       float64
	halfH       float64
	layer       uint32
	mask        uint32
	invMass     float64
	minCX       int32
	maxCX       int32
	minCY       int32
	maxCY       int32
	moved       bool
}

type spatialNode struct {
	entryIdx int32
	next     int32
}

// CollisionSystem provides high-performance, zero-allocation 2D broadphase spatial hashing,
// narrowphase circle/AABB collision resolution, trigger detection, world boundary clamping,
// and reusable spatial queries (QueryPoint, QueryCircle, QueryAABB, ResolveCircle).
type CollisionSystem struct {
	filter           *teishoku.Filter2[TransformComponent, ColliderComponent]
	transformBuilder *teishoku.Builder[TransformComponent]

	cellSize       float64
	invCellSize    float64
	iterations     int
	hasWorldBounds bool
	worldBounds    Rectangle
	onCollision    func(w *teishoku.World, hit CollisionHit)
	onTrigger      func(w *teishoku.World, hit CollisionHit)

	// Pre-allocated flat spatial hash grid & working buffers (0 B/op steady state).
	entries        []colliderEntry
	activeIndices  []int32 // indices of Dynamic and Trigger entries
	buckets        [collisionBucketCount]int32
	bucketStamp    [collisionBucketCount]uint32
	gridStamp      uint32
	nodes          []spatialNode
	visitStamp     []uint32
	curVisitStamp  uint32

	// Open-addressed pair deduplication table for per-frame OnCollision callbacks.
	reportedKeys   []uint64
	reportedStamp  []uint32
	framePairStamp uint32
	reportedCount  int

	// Deferred hit queues so callbacks run after resolved positions are committed.
	pendingCollisions []CollisionHit
	pendingTriggers   []CollisionHit

	initialized bool
}

// NewCollisionSystem creates a new CollisionSystem with pre-allocated flat spatial hash buffers.
func NewCollisionSystem(opts ...CollisionSystemOption) *CollisionSystem {
	s := &CollisionSystem{
		cellSize:          defaultCollisionCellSize,
		invCellSize:       1.0 / defaultCollisionCellSize,
		iterations:        defaultCollisionIterations,
		entries:           make([]colliderEntry, 0, 512),
		activeIndices:     make([]int32, 0, 64),
		nodes:             make([]spatialNode, 0, 1024),
		visitStamp:        make([]uint32, 512),
		reportedKeys:      make([]uint64, initialReportedCap),
		reportedStamp:     make([]uint32, initialReportedCap),
		pendingCollisions: make([]CollisionHit, 0, 64),
		pendingTriggers:   make([]CollisionHit, 0, 32),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// SetWorldBounds sets or updates the axis-aligned world bounds used to clamp dynamic bodies.
func (s *CollisionSystem) SetWorldBounds(bounds Rectangle) {
	if s == nil {
		return
	}
	minX, maxX := bounds.Min.X, bounds.Max.X
	if minX > maxX {
		minX, maxX = maxX, minX
	}
	minY, maxY := bounds.Min.Y, bounds.Max.Y
	if minY > maxY {
		minY, maxY = maxY, minY
	}
	s.worldBounds = Rectangle{Min: V(minX, minY), Max: V(maxX, maxY)}
	s.hasWorldBounds = true
}

// ClearWorldBounds disables world boundary clamping.
func (s *CollisionSystem) ClearWorldBounds() {
	if s == nil {
		return
	}
	s.hasWorldBounds = false
}

// SetOnCollision replaces the solid collision callback.
func (s *CollisionSystem) SetOnCollision(fn func(w *teishoku.World, hit CollisionHit)) {
	if s == nil {
		return
	}
	s.onCollision = fn
}

// SetOnTrigger replaces the trigger overlap callback.
func (s *CollisionSystem) SetOnTrigger(fn func(w *teishoku.World, hit CollisionHit)) {
	if s == nil {
		return
	}
	s.onTrigger = fn
}

// ActiveCount returns the number of active colliders indexed in the latest Update tick.
func (s *CollisionSystem) ActiveCount() int {
	if s == nil {
		return 0
	}
	return len(s.entries)
}

// Initialize binds the CollisionSystem's ECS filters and component accessors.
func (s *CollisionSystem) Initialize(w *teishoku.World) {
	if s == nil || s.initialized || w == nil {
		return
	}
	s.filter = teishoku.NewFilter2[TransformComponent, ColliderComponent](w)
	s.transformBuilder = teishoku.NewBuilder[TransformComponent](w)
	s.initialized = true
}

// Update indexes all enabled colliders into the flat spatial hash grid, runs iterative
// narrowphase collision resolution and trigger detection, commits moved dynamic transforms,
// and dispatches deduplicated OnCollision / OnTrigger callbacks.
func (s *CollisionSystem) Update(w *teishoku.World, dt float64) {
	if s == nil || w == nil {
		return
	}
	if !s.initialized {
		s.Initialize(w)
	}

	s.entries = s.entries[:0]
	s.activeIndices = s.activeIndices[:0]
	s.pendingCollisions = s.pendingCollisions[:0]
	s.pendingTriggers = s.pendingTriggers[:0]

	// 1. Collect all enabled valid colliders from ECS chunks.
	chunks := s.filter.Chunks()
	for chunks.Next() {
		entities := chunks.Entities()
		transforms, colliders := chunks.Get()
		for i := range colliders {
			c := &colliders[i]
			if !c.Enabled {
				continue
			}
			t := &transforms[i]
			cx := t.Position.X + c.Offset.X
			cy := t.Position.Y + c.Offset.Y
			if math.IsNaN(cx) || math.IsInf(cx, 0) || math.IsNaN(cy) || math.IsInf(cy, 0) {
				continue
			}

			var radius, halfW, halfH float64
			switch c.Shape {
			case ColliderCircle:
				if c.Radius <= 0 || math.IsNaN(c.Radius) || math.IsInf(c.Radius, 0) {
					continue
				}
				radius = c.Radius
				halfW = c.Radius
				halfH = c.Radius
			case ColliderAABB:
				if c.HalfWidth <= 0 || c.HalfHeight <= 0 ||
					math.IsNaN(c.HalfWidth) || math.IsInf(c.HalfWidth, 0) ||
					math.IsNaN(c.HalfHeight) || math.IsInf(c.HalfHeight, 0) {
					continue
				}
				halfW = c.HalfWidth
				halfH = c.HalfHeight
			default:
				continue
			}

			invMass := 0.0
			if c.BodyType == ColliderDynamic {
				if c.Mass > 0 && !math.IsNaN(c.Mass) && !math.IsInf(c.Mass, 0) {
					invMass = 1.0 / c.Mass
				} else {
					invMass = 1.0
				}
			}

			idx := int32(len(s.entries))
			s.entries = append(s.entries, colliderEntry{
				entity:   entities[i],
				shape:    c.Shape,
				bodyType: c.BodyType,
				cx:       cx,
				cy:       cy,
				offX:     c.Offset.X,
				offY:     c.Offset.Y,
				radius:   radius,
				halfW:    halfW,
				halfH:    halfH,
				layer:    c.Layer,
				mask:     c.Mask,
				invMass:  invMass,
			})
			if c.BodyType != ColliderStatic {
				s.activeIndices = append(s.activeIndices, idx)
			}
		}
	}

	n := len(s.entries)
	if cap(s.visitStamp) < n {
		s.visitStamp = make([]uint32, n)
	} else {
		s.visitStamp = s.visitStamp[:n]
	}

	// 2. Build flat spatial hash grid.
	s.rebuildGrid()

	if len(s.activeIndices) == 0 {
		return
	}

	if s.onCollision != nil {
		s.resetReportedPairs()
	}

	// 3. Run iterative solver passes over dynamic (and trigger on pass 0) entries.
	iters := s.iterations
	if iters < 1 {
		iters = 1
	}

	gridDirty := false
	for iter := 0; iter < iters; iter++ {
		if iter > 0 && gridDirty {
			s.rebuildGrid()
			gridDirty = false
		}

		for _, idxA := range s.activeIndices {
			a := &s.entries[idxA]
			if a.bodyType == ColliderTrigger && iter > 0 {
				continue
			}

			minCX, maxCX, minCY, maxCY := s.entryCellRange(a)
			stamp := s.nextVisitStamp()
			s.visitStamp[idxA] = stamp

			for cy := minCY; cy <= maxCY; cy++ {
				for cx := minCX; cx <= maxCX; cx++ {
					bucket := hashCell(cx, cy)
					if s.bucketStamp[bucket] != s.gridStamp {
						continue
					}
					for nodeIdx := s.buckets[bucket]; nodeIdx != emptySpatialBucket; nodeIdx = s.nodes[nodeIdx].next {
						idxB := s.nodes[nodeIdx].entryIdx
						if s.visitStamp[idxB] == stamp {
							continue
						}
						s.visitStamp[idxB] = stamp

						b := &s.entries[idxB]

						// Symmetry & pass guard: ensure every unordered active pair is tested once per pass.
						if b.bodyType != ColliderStatic {
							if idxA >= idxB {
								continue
							}
							if iter > 0 && b.bodyType == ColliderTrigger {
								continue
							}
						}

						// Layer/mask bidirectional compatibility check.
						if (a.layer&b.mask) == 0 || (b.layer&a.mask) == 0 {
							continue
						}

						// Fast AABB broadphase reject before exact narrowphase.
						if math.Abs(a.cx-b.cx) >= a.halfW+b.halfW || math.Abs(a.cy-b.cy) >= a.halfH+b.halfH {
							continue
						}

						nx, ny, depth, px, py, hit := narrowphaseOverlap(a, b)
						if !hit {
							continue
						}

						// Trigger overlap: notify once on pass 0, never push.
						if a.bodyType == ColliderTrigger || b.bodyType == ColliderTrigger {
							if iter == 0 && s.onTrigger != nil {
								s.pendingTriggers = append(s.pendingTriggers, CollisionHit{
									EntityA:   a.entity,
									EntityB:   b.entity,
									Normal:    V(nx, ny),
									Depth:     depth,
									Point:     V(px, py),
									IsTrigger: true,
								})
							}
							continue
						}

						// Solid collision resolution.
						if b.bodyType == ColliderStatic {
							// Dynamic A vs Static B: push A out by full Normal * Depth.
							a.cx += nx * depth
							a.cy += ny * depth
							a.moved = true
							if s.cellRangeChanged(a) {
								gridDirty = true
							}
						} else {
							// Dynamic A vs Dynamic B: split push by inverse mass ratio.
							invSum := a.invMass + b.invMass
							ratioA := 0.5
							if invSum > 0 {
								ratioA = a.invMass / invSum
							}
							ratioB := 1.0 - ratioA

							a.cx += nx * depth * ratioA
							a.cy += ny * depth * ratioA
							a.moved = true
							b.cx -= nx * depth * ratioB
							b.cy -= ny * depth * ratioB
							b.moved = true

							if s.cellRangeChanged(a) || s.cellRangeChanged(b) {
								gridDirty = true
							}
						}

						if s.onCollision != nil && s.markPairReported(idxA, idxB) {
							s.pendingCollisions = append(s.pendingCollisions, CollisionHit{
								EntityA:   a.entity,
								EntityB:   b.entity,
								Normal:    V(nx, ny),
								Depth:     depth,
								Point:     V(px, py),
								IsTrigger: false,
							})
						}
					}
				}
			}

			// Clamp dynamic body inside optional world bounds.
			if s.hasWorldBounds && a.bodyType == ColliderDynamic {
				if s.clampEntryToWorldBounds(a) && s.cellRangeChanged(a) {
					gridDirty = true
				}
			}
		}
	}

	// Keep spatial grid up-to-date for post-Update Query* / ResolveCircle calls if any dynamic body crossed cells.
	if gridDirty {
		s.rebuildGrid()
	}

	// 4. Commit resolved world positions back to TransformComponent for moved dynamic entities.
	for _, idx := range s.activeIndices {
		e := &s.entries[idx]
		if !e.moved {
			continue
		}
		if tr := s.transformBuilder.Get(e.entity); tr != nil {
			tr.Position.X = e.cx - e.offX
			tr.Position.Y = e.cy - e.offY
		}
	}

	// 5. Dispatch deferred callbacks after TransformComponents are committed.
	if s.onCollision != nil {
		for i := range s.pendingCollisions {
			s.onCollision(w, s.pendingCollisions[i])
		}
	}
	if s.onTrigger != nil {
		for i := range s.pendingTriggers {
			s.onTrigger(w, s.pendingTriggers[i])
		}
	}
}

// QueryPoint appends all active colliders matching mask whose shape contains pos into dst.
func (s *CollisionSystem) QueryPoint(pos Vector, mask uint32, dst []teishoku.Entity) []teishoku.Entity {
	if s == nil || len(s.entries) == 0 || mask == 0 {
		return dst
	}
	cx := cellCoord(pos.X, s.invCellSize)
	cy := cellCoord(pos.Y, s.invCellSize)
	bucket := hashCell(cx, cy)
	if s.bucketStamp[bucket] != s.gridStamp {
		return dst
	}

	stamp := s.nextVisitStamp()
	for nodeIdx := s.buckets[bucket]; nodeIdx != emptySpatialBucket; nodeIdx = s.nodes[nodeIdx].next {
		idx := s.nodes[nodeIdx].entryIdx
		if s.visitStamp[idx] == stamp {
			continue
		}
		s.visitStamp[idx] = stamp

		e := &s.entries[idx]
		if (e.layer & mask) == 0 {
			continue
		}
		switch e.shape {
		case ColliderCircle:
			dx := pos.X - e.cx
			dy := pos.Y - e.cy
			if dx*dx+dy*dy <= e.radius*e.radius {
				dst = append(dst, e.entity)
			}
		case ColliderAABB:
			if math.Abs(pos.X-e.cx) <= e.halfW && math.Abs(pos.Y-e.cy) <= e.halfH {
				dst = append(dst, e.entity)
			}
		}
	}
	return dst
}

// QueryCircle appends all active colliders matching mask that overlap the given circle into dst.
func (s *CollisionSystem) QueryCircle(center Vector, radius float64, mask uint32, dst []teishoku.Entity) []teishoku.Entity {
	if s == nil || len(s.entries) == 0 || mask == 0 {
		return dst
	}
	if radius < 0 {
		radius = 0
	}
	minCX := cellCoord(center.X-radius, s.invCellSize)
	maxCX := cellCoord(center.X+radius, s.invCellSize)
	minCY := cellCoord(center.Y-radius, s.invCellSize)
	maxCY := cellCoord(center.Y+radius, s.invCellSize)

	rSq := radius * radius
	stamp := s.nextVisitStamp()
	for cy := minCY; cy <= maxCY; cy++ {
		for cx := minCX; cx <= maxCX; cx++ {
			bucket := hashCell(cx, cy)
			if s.bucketStamp[bucket] != s.gridStamp {
				continue
			}
			for nodeIdx := s.buckets[bucket]; nodeIdx != emptySpatialBucket; nodeIdx = s.nodes[nodeIdx].next {
				idx := s.nodes[nodeIdx].entryIdx
				if s.visitStamp[idx] == stamp {
					continue
				}
				s.visitStamp[idx] = stamp

				e := &s.entries[idx]
				if (e.layer & mask) == 0 {
					continue
				}
				switch e.shape {
				case ColliderCircle:
					dx := center.X - e.cx
					dy := center.Y - e.cy
					rSum := radius + e.radius
					if dx*dx+dy*dy <= rSum*rSum {
						dst = append(dst, e.entity)
					}
				case ColliderAABB:
					closestX := Clamp(center.X, e.cx-e.halfW, e.cx+e.halfW)
					closestY := Clamp(center.Y, e.cy-e.halfH, e.cy+e.halfH)
					dx := center.X - closestX
					dy := center.Y - closestY
					if dx*dx+dy*dy <= rSq {
						dst = append(dst, e.entity)
					}
				}
			}
		}
	}
	return dst
}

// QueryAABB appends all active colliders matching mask that overlap rect into dst.
func (s *CollisionSystem) QueryAABB(rect Rectangle, mask uint32, dst []teishoku.Entity) []teishoku.Entity {
	if s == nil || len(s.entries) == 0 || mask == 0 {
		return dst
	}
	minX, maxX := rect.Min.X, rect.Max.X
	if minX > maxX {
		minX, maxX = maxX, minX
	}
	minY, maxY := rect.Min.Y, rect.Max.Y
	if minY > maxY {
		minY, maxY = maxY, minY
	}
	rcx := (minX + maxX) * 0.5
	rcy := (minY + maxY) * 0.5
	rhw := (maxX - minX) * 0.5
	rhh := (maxY - minY) * 0.5

	minCX := cellCoord(minX, s.invCellSize)
	maxCX := cellCoord(maxX, s.invCellSize)
	minCY := cellCoord(minY, s.invCellSize)
	maxCY := cellCoord(maxY, s.invCellSize)

	stamp := s.nextVisitStamp()
	for cy := minCY; cy <= maxCY; cy++ {
		for cx := minCX; cx <= maxCX; cx++ {
			bucket := hashCell(cx, cy)
			if s.bucketStamp[bucket] != s.gridStamp {
				continue
			}
			for nodeIdx := s.buckets[bucket]; nodeIdx != emptySpatialBucket; nodeIdx = s.nodes[nodeIdx].next {
				idx := s.nodes[nodeIdx].entryIdx
				if s.visitStamp[idx] == stamp {
					continue
				}
				s.visitStamp[idx] = stamp

				e := &s.entries[idx]
				if (e.layer & mask) == 0 {
					continue
				}
				switch e.shape {
				case ColliderCircle:
					closestX := Clamp(e.cx, minX, maxX)
					closestY := Clamp(e.cy, minY, maxY)
					dx := e.cx - closestX
					dy := e.cy - closestY
					if dx*dx+dy*dy <= e.radius*e.radius {
						dst = append(dst, e.entity)
					}
				case ColliderAABB:
					if math.Abs(rcx-e.cx) <= rhw+e.halfW && math.Abs(rcy-e.cy) <= rhh+e.halfH {
						dst = append(dst, e.entity)
					}
				}
			}
		}
	}
	return dst
}

// ResolveCircle smoothly resolves a probe circle (pos, radius) against all static colliders
// matching mask (and optional WorldBounds), returning the resolved world position.
func (s *CollisionSystem) ResolveCircle(pos Vector, radius float64, mask uint32) Vector {
	if s == nil {
		return pos
	}
	if radius < 0 {
		radius = 0
	}

	probe := colliderEntry{
		shape:    ColliderCircle,
		bodyType: ColliderDynamic,
		cx:       pos.X,
		cy:       pos.Y,
		radius:   radius,
		halfW:    radius,
		halfH:    radius,
	}

	iters := s.iterations
	if iters < 1 {
		iters = 1
	}

	if len(s.entries) > 0 && mask != 0 && radius > 0 {
		for iter := 0; iter < iters; iter++ {
			minCX := cellCoord(probe.cx-radius, s.invCellSize)
			maxCX := cellCoord(probe.cx+radius, s.invCellSize)
			minCY := cellCoord(probe.cy-radius, s.invCellSize)
			maxCY := cellCoord(probe.cy+radius, s.invCellSize)

			stamp := s.nextVisitStamp()
			moved := false
			for cy := minCY; cy <= maxCY; cy++ {
				for cx := minCX; cx <= maxCX; cx++ {
					bucket := hashCell(cx, cy)
					if s.bucketStamp[bucket] != s.gridStamp {
						continue
					}
					for nodeIdx := s.buckets[bucket]; nodeIdx != emptySpatialBucket; nodeIdx = s.nodes[nodeIdx].next {
						idx := s.nodes[nodeIdx].entryIdx
						if s.visitStamp[idx] == stamp {
							continue
						}
						s.visitStamp[idx] = stamp

						e := &s.entries[idx]
						if e.bodyType != ColliderStatic || (e.layer&mask) == 0 {
							continue
						}
						if math.Abs(probe.cx-e.cx) >= probe.halfW+e.halfW || math.Abs(probe.cy-e.cy) >= probe.halfH+e.halfH {
							continue
						}
						nx, ny, depth, _, _, hit := narrowphaseOverlap(&probe, e)
						if hit {
							probe.cx += nx * depth
							probe.cy += ny * depth
							moved = true
						}
					}
				}
			}
			if s.hasWorldBounds {
				s.clampEntryToWorldBounds(&probe)
			}
			if !moved {
				break
			}
		}
	} else if s.hasWorldBounds {
		s.clampEntryToWorldBounds(&probe)
	}

	return V(probe.cx, probe.cy)
}

func (s *CollisionSystem) rebuildGrid() {
	s.gridStamp++
	if s.gridStamp == 0 {
		clear(s.bucketStamp[:])
		s.gridStamp = 1
	}
	s.nodes = s.nodes[:0]

	stamp := s.gridStamp
	for i := range s.entries {
		e := &s.entries[i]
		minCX, maxCX, minCY, maxCY := s.entryCellRange(e)
		e.minCX = minCX
		e.maxCX = maxCX
		e.minCY = minCY
		e.maxCY = maxCY

		entryIdx := int32(i)
		for cy := minCY; cy <= maxCY; cy++ {
			for cx := minCX; cx <= maxCX; cx++ {
				bucket := hashCell(cx, cy)
				head := emptySpatialBucket
				if s.bucketStamp[bucket] == stamp {
					head = s.buckets[bucket]
				}
				nodeIdx := int32(len(s.nodes))
				s.nodes = append(s.nodes, spatialNode{
					entryIdx: entryIdx,
					next:     head,
				})
				s.buckets[bucket] = nodeIdx
				s.bucketStamp[bucket] = stamp
			}
		}
	}
}

func (s *CollisionSystem) entryCellRange(e *colliderEntry) (minCX, maxCX, minCY, maxCY int32) {
	inv := s.invCellSize
	return cellCoord(e.cx-e.halfW, inv),
		cellCoord(e.cx+e.halfW, inv),
		cellCoord(e.cy-e.halfH, inv),
		cellCoord(e.cy+e.halfH, inv)
}

func (s *CollisionSystem) cellRangeChanged(e *colliderEntry) bool {
	minCX, maxCX, minCY, maxCY := s.entryCellRange(e)
	return minCX != e.minCX || maxCX != e.maxCX || minCY != e.minCY || maxCY != e.maxCY
}

func (s *CollisionSystem) nextVisitStamp() uint32 {
	s.curVisitStamp++
	if s.curVisitStamp == 0 {
		clear(s.visitStamp)
		s.curVisitStamp = 1
	}
	return s.curVisitStamp
}

func (s *CollisionSystem) clampEntryToWorldBounds(e *colliderEntry) bool {
	minX := s.worldBounds.Min.X + e.halfW
	maxX := s.worldBounds.Max.X - e.halfW
	minY := s.worldBounds.Min.Y + e.halfH
	maxY := s.worldBounds.Max.Y - e.halfH

	oldX, oldY := e.cx, e.cy
	if minX > maxX {
		e.cx = (s.worldBounds.Min.X + s.worldBounds.Max.X) * 0.5
	} else if e.cx < minX {
		e.cx = minX
	} else if e.cx > maxX {
		e.cx = maxX
	}

	if minY > maxY {
		e.cy = (s.worldBounds.Min.Y + s.worldBounds.Max.Y) * 0.5
	} else if e.cy < minY {
		e.cy = minY
	} else if e.cy > maxY {
		e.cy = maxY
	}

	if e.cx != oldX || e.cy != oldY {
		e.moved = true
		return true
	}
	return false
}

func (s *CollisionSystem) resetReportedPairs() {
	s.framePairStamp++
	if s.framePairStamp == 0 {
		clear(s.reportedStamp)
		s.framePairStamp = 1
	}
	s.reportedCount = 0
}

func (s *CollisionSystem) markPairReported(idxA, idxB int32) bool {
	lo, hi := idxA, idxB
	if lo > hi {
		lo, hi = hi, lo
	}
	key := (uint64(uint32(lo)) << 32) | uint64(uint32(hi))

	// Grow open-addressed table if load factor exceeds 50% (rare; 0 allocs in steady state).
	if (s.reportedCount+1)*2 >= len(s.reportedKeys) {
		s.growReportedPairs()
	}

	mask := uint64(len(s.reportedKeys) - 1)
	slot := hashPairKey(key) & mask
	stamp := s.framePairStamp
	for {
		if s.reportedStamp[slot] != stamp {
			s.reportedStamp[slot] = stamp
			s.reportedKeys[slot] = key
			s.reportedCount++
			return true
		}
		if s.reportedKeys[slot] == key {
			return false
		}
		slot = (slot + 1) & mask
	}
}

func (s *CollisionSystem) growReportedPairs() {
	oldKeys := s.reportedKeys
	oldStamps := s.reportedStamp
	newCap := len(oldKeys) * 2
	if newCap < initialReportedCap {
		newCap = initialReportedCap
	}
	newKeys := make([]uint64, newCap)
	newStamps := make([]uint32, newCap)
	mask := uint64(newCap - 1)
	stamp := s.framePairStamp
	for i := range oldKeys {
		if oldStamps[i] != stamp {
			continue
		}
		k := oldKeys[i]
		slot := hashPairKey(k) & mask
		for newStamps[slot] == stamp {
			slot = (slot + 1) & mask
		}
		newStamps[slot] = stamp
		newKeys[slot] = k
	}
	s.reportedKeys = newKeys
	s.reportedStamp = newStamps
}

func cellCoord(v, invCell float64) int32 {
	return int32(math.Floor(v * invCell))
}

func hashCell(cx, cy int32) uint32 {
	return (uint32(cx)*73856093 ^ uint32(cy)*19349663) & collisionBucketMask
}

func hashPairKey(k uint64) uint64 {
	k ^= k >> 33
	k *= 0xff51afd7ed558ccd
	k ^= k >> 33
	k *= 0xc4ceb9fe1a85ec53
	k ^= k >> 33
	return k
}

// narrowphaseOverlap computes the exact MTV separating A from B.
// Returned normal (nx, ny) is a unit vector pointing from B toward A, with depth > 0.
func narrowphaseOverlap(a, b *colliderEntry) (nx, ny, depth, px, py float64, hit bool) {
	switch a.shape {
	case ColliderCircle:
		if b.shape == ColliderCircle {
			return overlapCircleCircle(a, b)
		}
		return overlapCircleAABB(a, b)
	case ColliderAABB:
		if b.shape == ColliderAABB {
			return overlapAABBAABB(a, b)
		}
		// B is Circle, A is AABB: compute normal pointing from A toward B, then negate.
		nx, ny, depth, px, py, hit = overlapCircleAABB(b, a)
		return -nx, -ny, depth, px, py, hit
	default:
		return 0, 0, 0, 0, 0, false
	}
}

func overlapCircleCircle(a, b *colliderEntry) (nx, ny, depth, px, py float64, hit bool) {
	dx := a.cx - b.cx
	dy := a.cy - b.cy
	rSum := a.radius + b.radius
	distSq := dx*dx + dy*dy
	if distSq >= rSum*rSum {
		return 0, 0, 0, 0, 0, false
	}
	if distSq > 1e-12 {
		dist := math.Sqrt(distSq)
		inv := 1.0 / dist
		nx = dx * inv
		ny = dy * inv
		depth = rSum - dist
		contactDist := b.radius - depth*0.5
		px = b.cx + nx*contactDist
		py = b.cy + ny*contactDist
		return nx, ny, depth, px, py, true
	}
	// Concentric circles: deterministic push along +X.
	return 1, 0, rSum, a.cx, a.cy, true
}

func overlapAABBAABB(a, b *colliderEntry) (nx, ny, depth, px, py float64, hit bool) {
	dx := a.cx - b.cx
	ox := (a.halfW + b.halfW) - math.Abs(dx)
	if ox <= 0 {
		return 0, 0, 0, 0, 0, false
	}
	dy := a.cy - b.cy
	oy := (a.halfH + b.halfH) - math.Abs(dy)
	if oy <= 0 {
		return 0, 0, 0, 0, 0, false
	}

	if ox < oy {
		depth = ox
		if dx >= 0 {
			nx = 1
			px = b.cx + b.halfW - ox*0.5
		} else {
			nx = -1
			px = b.cx - b.halfW + ox*0.5
		}
		py = 0.5 * (math.Max(a.cy-a.halfH, b.cy-b.halfH) + math.Min(a.cy+a.halfH, b.cy+b.halfH))
		return nx, 0, depth, px, py, true
	}

	depth = oy
	if dy >= 0 {
		ny = 1
		py = b.cy + b.halfH - oy*0.5
	} else {
		ny = -1
		py = b.cy - b.halfH + oy*0.5
	}
	px = 0.5 * (math.Max(a.cx-a.halfW, b.cx-b.halfW) + math.Min(a.cx+a.halfW, b.cx+b.halfW))
	return 0, ny, depth, px, py, true
}

func overlapCircleAABB(circle, box *colliderEntry) (nx, ny, depth, px, py float64, hit bool) {
	minX := box.cx - box.halfW
	maxX := box.cx + box.halfW
	minY := box.cy - box.halfH
	maxY := box.cy + box.halfH

	closestX := Clamp(circle.cx, minX, maxX)
	closestY := Clamp(circle.cy, minY, maxY)
	dx := circle.cx - closestX
	dy := circle.cy - closestY
	distSq := dx*dx + dy*dy

	if distSq > 1e-12 {
		if distSq >= circle.radius*circle.radius {
			return 0, 0, 0, 0, 0, false
		}
		dist := math.Sqrt(distSq)
		inv := 1.0 / dist
		return dx * inv, dy * inv, circle.radius - dist, closestX, closestY, true
	}

	// Circle center lies inside or on the boundary of the AABB: push out through nearest face.
	leftPen := circle.cx - minX
	rightPen := maxX - circle.cx
	topPen := circle.cy - minY
	botPen := maxY - circle.cy

	minPen := leftPen
	nx, ny = -1, 0
	px, py = minX, circle.cy

	if rightPen < minPen {
		minPen = rightPen
		nx, ny = 1, 0
		px, py = maxX, circle.cy
	}
	if topPen < minPen {
		minPen = topPen
		nx, ny = 0, -1
		px, py = circle.cx, minY
	}
	if botPen < minPen {
		minPen = botPen
		nx, ny = 0, 1
		px, py = circle.cx, maxY
	}

	return nx, ny, minPen + circle.radius, px, py, true
}
