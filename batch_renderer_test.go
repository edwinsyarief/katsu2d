package katsu2d

import (
	"math"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
)

func TestBatchRendererAddCustomMeshesSliceAxisAlignedEquivalence(t *testing.T) {
	img := ebiten.NewImage(16, 16)
	defer img.Deallocate()

	// Build source mesh with non-zero vertStart/indStart offsets.
	verts := make([]ebiten.Vertex, 12)
	for i := range verts {
		verts[i] = ebiten.Vertex{
			DstX:   float32(i)*7.25 - 15.5,
			DstY:   float32(i)*-4.5 + 22.75,
			SrcX:   float32(i % 4),
			SrcY:   float32(i / 4),
			ColorR: 0.25 + float32(i)*0.05,
			ColorG: 0.5,
			ColorB: 0.75,
			ColorA: 1.0,
		}
	}
	inds := []uint16{0, 1, 2, 3, 4, 5, 4, 6, 5, 5, 6, 7, 6, 8, 9}
	const (
		vertStart = 3
		vertCount = 7
		indStart  = 4
		indCount  = 9
	)

	// Reference transform matching general float64 path.
	verify := func(name string, m Matrix, useVM bool) {
		t.Helper()
		rdr := NewBatchRenderer()
		if useVM {
			rdr.SetViewMatrix(m)
		}
		rdr.AddCustomMeshesSliceWithOptions(verts, inds, vertStart, vertCount, indStart, indCount, img, ebiten.BlendSourceOver, ebiten.AddressUnsafe, false)
		if len(rdr.vertices) != vertCount || len(rdr.indices) != indCount {
			t.Fatalf("%s: expected %d verts / %d inds, got %d / %d",
				name, vertCount, indCount, len(rdr.vertices), len(rdr.indices))
		}
		va, vb, vtx := m.Element(0, 0), m.Element(0, 1), m.Element(0, 2)
		vc, vd, vty := m.Element(1, 0), m.Element(1, 1), m.Element(1, 2)
		for i := 0; i < vertCount; i++ {
			want := verts[vertStart+i]
			if useVM {
				x, y := float64(want.DstX), float64(want.DstY)
				want.DstX = float32(va*x + vb*y + vtx)
				want.DstY = float32(vc*x + vd*y + vty)
			}
			got := rdr.vertices[i]
			if math.Abs(float64(got.DstX-want.DstX)) > 1e-4 || math.Abs(float64(got.DstY-want.DstY)) > 1e-4 {
				t.Fatalf("%s vert[%d]: got (%.6f, %.6f), want (%.6f, %.6f)",
					name, i, got.DstX, got.DstY, want.DstX, want.DstY)
			}
			if got.SrcX != want.SrcX || got.SrcY != want.SrcY ||
				got.ColorR != want.ColorR || got.ColorG != want.ColorG || got.ColorB != want.ColorB || got.ColorA != want.ColorA {
				t.Fatalf("%s vert[%d] attributes mismatch: got %+v, want %+v", name, i, got, want)
			}
		}
		for i := 0; i < indCount; i++ {
			wantIdx := inds[indStart+i] - uint16(vertStart)
			if rdr.indices[i] != wantIdx {
				t.Fatalf("%s ind[%d]: got %d, want %d", name, i, rdr.indices[i], wantIdx)
			}
		}
	}

	var axisAligned Matrix
	axisAligned.Scale(1.75, 0.85)
	axisAligned.Translate(-33.25, 19.5)
	if axisAligned.Element(0, 1) != 0 || axisAligned.Element(1, 0) != 0 {
		t.Fatalf("expected axis-aligned matrix, got vb=%v vc=%v", axisAligned.Element(0, 1), axisAligned.Element(1, 0))
	}
	verify("axis-aligned", axisAligned, true)

	var rotated Matrix
	rotated.Scale(1.2, 0.9)
	rotated.Rotate(0.37)
	rotated.Translate(12.5, -8.25)
	verify("rotated", rotated, true)

	var identity Matrix
	verify("no-view-matrix", identity, false)

	// Verify second append rebases indices properly and runs with zero heap allocations.
	rdr := NewBatchRenderer()
	rdr.SetViewMatrix(axisAligned)
	rdr.AddCustomMeshesSliceWithOptions(verts, inds, vertStart, vertCount, indStart, indCount, img, ebiten.BlendSourceOver, ebiten.AddressUnsafe, false)
	rdr.AddCustomMeshesSliceWithOptions(verts, inds, vertStart, vertCount, indStart, indCount, img, ebiten.BlendSourceOver, ebiten.AddressUnsafe, false)
	if len(rdr.vertices) != vertCount*2 || len(rdr.indices) != indCount*2 {
		t.Fatalf("second append length mismatch: %d verts / %d inds", len(rdr.vertices), len(rdr.indices))
	}
	for i := 0; i < indCount; i++ {
		want := uint16(vertCount) + (inds[indStart+i] - uint16(vertStart))
		if rdr.indices[indCount+i] != want {
			t.Fatalf("second append ind[%d]: got %d, want %d", i, rdr.indices[indCount+i], want)
		}
	}

	// Zero-alloc check in steady state (reset length between calls without Flush needing a screen).
	if allocs := testing.AllocsPerRun(50, func() {
		rdr.vertices = rdr.vertices[:0]
		rdr.indices = rdr.indices[:0]
		rdr.AddCustomMeshesSliceWithOptions(verts, inds, vertStart, vertCount, indStart, indCount, img, ebiten.BlendSourceOver, ebiten.AddressUnsafe, false)
	}); allocs != 0 {
		t.Fatalf("expected 0 allocations in AddCustomMeshesSliceWithOptions axis-aligned fast path, got %.1f", allocs)
	}
}
