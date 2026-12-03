package katsu2d

import (
	"sync"

	"github.com/edwinsyarief/teishoku"
)

// MaxObjectsPerNode defines the maximum number of entities a node holds before subdividing.
const MaxObjectsPerNode = 16

// MaxDepth defines the maximum subdivision depth of the quadtree.
const MaxDepth = 10

var nodePool = sync.Pool{
	New: func() any {
		return &quadtreeNode{
			objects: make([]teishoku.Entity, 0, MaxObjectsPerNode+1),
		}
	},
}

// Quadtree partitions 2D space into recursive rectangular nodes for fast spatial queries.
type Quadtree struct {
	root    *quadtreeNode
	world   *teishoku.World
	builder *teishoku.Builder[TransformComponent]
	bounds  Rectangle
}

// NewQuadtree creates a new Quadtree covering the specified world bounds.
func NewQuadtree(world *teishoku.World, bounds Rectangle) *Quadtree {
	b := teishoku.NewBuilder[TransformComponent](world)
	root := newQuadtreeNode(bounds, 0, b)
	return &Quadtree{
		world:   world,
		root:    root,
		builder: b,
		bounds:  bounds,
	}
}

// Bounds returns the root rectangular bounds of the quadtree.
func (q *Quadtree) Bounds() Rectangle {
	return q.bounds
}

// Insert adds an entity with a TransformComponent to the quadtree.
func (q *Quadtree) Insert(e teishoku.Entity) {
	if q == nil || q.root == nil {
		return
	}
	t := q.builder.Get(e)
	if t == nil {
		return
	}
	q.root.insert(e, Vector(t.Position))
}

// InsertAt adds an entity to the quadtree using an explicit world position.
func (q *Quadtree) InsertAt(e teishoku.Entity, pos Vector) {
	if q == nil || q.root == nil {
		return
	}
	q.root.insert(e, pos)
}

// PruneDead removes all entities that are no longer valid in w (or lack a TransformComponent)
// from the quadtree in-place, collapsing empty child subtrees back to the node pool.
// Returns the number of pruned entity entries.
func (q *Quadtree) PruneDead(w *teishoku.World) int {
	if q == nil || q.root == nil || w == nil {
		return 0
	}
	return q.root.pruneDead(w)
}

// PruneDeadInBounds removes all dead or invalid entities whose quadtree nodes intersect
// bounds, collapsing empty child subtrees back to the node pool. This avoids walking
// unrelated regions of the world when unloading a single streamed chunk.
func (q *Quadtree) PruneDeadInBounds(w *teishoku.World, bounds Rectangle) int {
	if q == nil || q.root == nil || w == nil || bounds.IsEmpty() {
		return 0
	}
	return q.root.pruneDeadInBounds(w, bounds)
}

// RemoveInBounds removes all entities positioned inside bounds from the quadtree in-place,
// releasing any completely covered subtrees in O(subtree) without per-entity ECS lookups.
// Returns the number of removed entity entries.
func (q *Quadtree) RemoveInBounds(bounds Rectangle) int {
	if q == nil || q.root == nil || bounds.IsEmpty() {
		return 0
	}
	return q.root.removeInBounds(bounds)
}

// Query returns all entities within the given rectangular bounds.
func (q *Quadtree) Query(bounds Rectangle) []teishoku.Entity {
	return q.QueryInto(bounds, nil)
}

// QueryInto appends all entities within bounds into dst (reusing dst's capacity) and returns it.
func (q *Quadtree) QueryInto(bounds Rectangle, dst []teishoku.Entity) []teishoku.Entity {
	dst = dst[:0]
	q.root.query(bounds, &dst)
	return dst
}

// QueryCircle returns all entities within the given circular area.
func (q *Quadtree) QueryCircle(center Vector, radius float64) []teishoku.Entity {
	return q.QueryCircleInto(center, radius, nil)
}

// QueryCircleInto appends all entities within the circle into dst (reusing dst's capacity) and returns it.
func (q *Quadtree) QueryCircleInto(center Vector, radius float64, dst []teishoku.Entity) []teishoku.Entity {
	dst = dst[:0]
	q.root.queryCircle(center, radius, radius*radius, &dst)
	return dst
}

// Clear releases all nodes back to the pool and resets the quadtree to an empty root.
func (q *Quadtree) Clear() {
	if q.root != nil {
		q.root.release()
	}
	q.root = newQuadtreeNode(q.bounds, 0, q.builder)
}

type quadtreeNode struct {
	children [4]*quadtreeNode
	builder  *teishoku.Builder[TransformComponent]
	objects  []teishoku.Entity
	bounds   Rectangle
	midX     float64
	midY     float64
	depth    int
}

func newQuadtreeNode(bounds Rectangle, depth int, builder *teishoku.Builder[TransformComponent]) *quadtreeNode {
	n := nodePool.Get().(*quadtreeNode)
	n.bounds = bounds
	n.depth = depth
	n.builder = builder
	n.objects = n.objects[:0]
	n.midX = 0
	n.midY = 0
	n.children = [4]*quadtreeNode{}
	return n
}

func (n *quadtreeNode) release() {
	for i, child := range n.children {
		if child != nil {
			child.release()
			n.children[i] = nil
		}
	}
	n.objects = n.objects[:0]
	n.builder = nil
	nodePool.Put(n)
}

func (n *quadtreeNode) childIndex(pos Vector) int {
	idx := 0
	if pos.X >= n.midX {
		idx |= 1
	}
	if pos.Y >= n.midY {
		idx |= 2
	}
	return idx
}

func (n *quadtreeNode) insert(e teishoku.Entity, pos Vector) {
	if !n.bounds.Contains(pos) {
		return
	}
	if n.children[0] != nil {
		n.children[n.childIndex(pos)].insert(e, pos)
		return
	}

	n.objects = append(n.objects, e)
	if len(n.objects) > MaxObjectsPerNode && n.depth < MaxDepth {
		n.subdivide()
		for _, existing := range n.objects {
			if existingT := n.builder.Get(existing); existingT != nil {
				existingPos := Vector(existingT.Position)
				n.children[n.childIndex(existingPos)].insert(existing, existingPos)
			}
		}
		n.objects = n.objects[:0]
	}
}

func (n *quadtreeNode) subdivide() {
	n.midX = (n.bounds.Min.X + n.bounds.Max.X) * 0.5
	n.midY = (n.bounds.Min.Y + n.bounds.Max.Y) * 0.5
	nextDepth := n.depth + 1

	n.children[0] = newQuadtreeNode(Rectangle{Min: n.bounds.Min, Max: Vector{X: n.midX, Y: n.midY}}, nextDepth, n.builder)
	n.children[1] = newQuadtreeNode(Rectangle{Min: Vector{X: n.midX, Y: n.bounds.Min.Y}, Max: Vector{X: n.bounds.Max.X, Y: n.midY}}, nextDepth, n.builder)
	n.children[2] = newQuadtreeNode(Rectangle{Min: Vector{X: n.bounds.Min.X, Y: n.midY}, Max: Vector{X: n.midX, Y: n.bounds.Max.Y}}, nextDepth, n.builder)
	n.children[3] = newQuadtreeNode(Rectangle{Min: Vector{X: n.midX, Y: n.midY}, Max: n.bounds.Max}, nextDepth, n.builder)
}

func (n *quadtreeNode) query(bounds Rectangle, result *[]teishoku.Entity) {
	if !n.bounds.Intersects(bounds) {
		return
	}
	if n.children[0] == nil {
		for _, e := range n.objects {
			if t := n.builder.Get(e); t != nil && bounds.Contains(Vector(t.Position)) {
				*result = append(*result, e)
			}
		}
		return
	}
	for _, child := range n.children {
		child.query(bounds, result)
	}
}

func (n *quadtreeNode) queryCircle(center Vector, radius, radiusSq float64, result *[]teishoku.Entity) {
	if !n.bounds.IntersectsCircle(center, radius) {
		return
	}
	if n.children[0] == nil {
		for _, e := range n.objects {
			if t := n.builder.Get(e); t != nil && center.DistanceSquaredTo(Vector(t.Position)) <= radiusSq {
				*result = append(*result, e)
			}
		}
		return
	}
	for _, child := range n.children {
		child.queryCircle(center, radius, radiusSq, result)
	}
}

func (n *quadtreeNode) pruneDead(w *teishoku.World) int {
	if n.children[0] == nil {
		kept := 0
		pruned := 0
		for _, e := range n.objects {
			if w.IsValid(e) && n.builder.Get(e) != nil {
				n.objects[kept] = e
				kept++
			} else {
				pruned++
			}
		}
		n.objects = n.objects[:kept]
		return pruned
	}

	pruned := 0
	allEmptyLeaves := true
	for _, child := range n.children {
		pruned += child.pruneDead(w)
		if child.children[0] != nil || len(child.objects) > 0 {
			allEmptyLeaves = false
		}
	}
	if allEmptyLeaves {
		for i, child := range n.children {
			child.release()
			n.children[i] = nil
		}
	}
	return pruned
}

func rectContainsRect(outer, inner Rectangle) bool {
	return inner.Min.X >= outer.Min.X &&
		inner.Min.Y >= outer.Min.Y &&
		inner.Max.X <= outer.Max.X &&
		inner.Max.Y <= outer.Max.Y
}

func (n *quadtreeNode) countAndReleaseChildren() int {
	if n.children[0] == nil {
		cnt := len(n.objects)
		n.objects = n.objects[:0]
		return cnt
	}
	removed := 0
	for i, child := range n.children {
		if child != nil {
			removed += child.countAndReleaseChildren()
			child.builder = nil
			nodePool.Put(child)
			n.children[i] = nil
		}
	}
	return removed
}

func (n *quadtreeNode) pruneDeadInBounds(w *teishoku.World, bounds Rectangle) int {
	if !n.bounds.Intersects(bounds) {
		return 0
	}
	if n.children[0] == nil {
		kept := 0
		pruned := 0
		for _, e := range n.objects {
			if w.IsValid(e) && n.builder.Get(e) != nil {
				n.objects[kept] = e
				kept++
			} else {
				pruned++
			}
		}
		n.objects = n.objects[:kept]
		return pruned
	}

	pruned := 0
	allEmptyLeaves := true
	for _, child := range n.children {
		pruned += child.pruneDeadInBounds(w, bounds)
		if child.children[0] != nil || len(child.objects) > 0 {
			allEmptyLeaves = false
		}
	}
	if allEmptyLeaves {
		for i, child := range n.children {
			child.release()
			n.children[i] = nil
		}
	}
	return pruned
}

func (n *quadtreeNode) removeInBounds(bounds Rectangle) int {
	if !n.bounds.Intersects(bounds) {
		return 0
	}
	if rectContainsRect(bounds, n.bounds) {
		return n.countAndReleaseChildren()
	}
	if n.children[0] == nil {
		kept := 0
		removed := 0
		for _, e := range n.objects {
			t := n.builder.Get(e)
			if t == nil || bounds.Contains(Vector(t.Position)) {
				removed++
				continue
			}
			n.objects[kept] = e
			kept++
		}
		n.objects = n.objects[:kept]
		return removed
	}

	removed := 0
	allEmptyLeaves := true
	for _, child := range n.children {
		removed += child.removeInBounds(bounds)
		if child.children[0] != nil || len(child.objects) > 0 {
			allEmptyLeaves = false
		}
	}
	if allEmptyLeaves {
		for i, child := range n.children {
			child.release()
			n.children[i] = nil
		}
	}
	return removed
}
