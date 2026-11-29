package coordinator

import (
	"math"

	"chrome-window-tiler-hub/internal/model"
)

// LayoutContext holds the resolved spatial context passed to StrategySpec.ComputePositions.
type LayoutContext struct {
	AreaBounds    model.Rect
	StartRect     model.Rect
	AnchorType    string
	WinBorderComp bool
}

// StrategySpec encapsulates layout calculation per strategy type (Open-Closed Principle).
type StrategySpec interface {
	Type() string
	ComputePositions(ctx LayoutContext, units []model.WindowUnit) []model.LayoutRect
}

type gridStrategySpec struct {
	cfg model.GridStrategy
}

func (g gridStrategySpec) Type() string { return "grid" }

func (g gridStrategySpec) ComputePositions(ctx LayoutContext, units []model.WindowUnit) []model.LayoutRect {
	count := len(units)
	if count <= 0 {
		return nil
	}
	gridContainer := ctx.AreaBounds
	if ctx.AnchorType != "monitorArea" {
		// Relaxed threshold (200x150) matches minimum valid window bounds so single-row fixedRect+grid bands work cleanly.
		if ctx.StartRect.Width >= 200 && ctx.StartRect.Height >= 150 {
			compX, compY, edgeTolX := 0, 0, 0
			if ctx.WinBorderComp {
				compX, compY, edgeTolX = 14, 7, 7
			}
			gridContainer = model.Rect{
				Left:   ctx.StartRect.Left + edgeTolX,
				Top:    ctx.StartRect.Top,
				Width:  max(200, ctx.StartRect.Width-compX),
				Height: max(150, ctx.StartRect.Height-compY),
			}
		}
	}
	// Pure dense order (Model 1): unit[i] always maps to grid cell i.
	return ComputeGridPositions(gridContainer, g.cfg.Cols, g.cfg.Rows, count, g.cfg.Gap, ctx.WinBorderComp)
}

type tileStrategySpec struct {
	cfg model.TileStrategy
}

func (t tileStrategySpec) Type() string { return "tile" }

func (t tileStrategySpec) ComputePositions(ctx LayoutContext, units []model.WindowUnit) []model.LayoutRect {
	return ComputeAlignedPositionsForUnits(
		ctx.StartRect,
		units,
		ctx.AreaBounds,
		t.cfg.Gap,
		ctx.WinBorderComp,
		t.cfg.WrapMode,
		t.cfg.MaxPerRow,
		t.cfg.BreakByProfile,
	)
}

type cascadeStrategySpec struct {
	cfg model.CascadeStrategy
}

func (c cascadeStrategySpec) Type() string { return "cascade" }

func (c cascadeStrategySpec) ComputePositions(ctx LayoutContext, units []model.WindowUnit) []model.LayoutRect {
	return ComputeCascadePositions(ctx.StartRect, len(units), ctx.AreaBounds, c.cfg.OffsetX, c.cfg.OffsetY, ctx.WinBorderComp)
}

type stackStrategySpec struct{}

func (stackStrategySpec) Type() string { return "stack" }

func (stackStrategySpec) ComputePositions(ctx LayoutContext, units []model.WindowUnit) []model.LayoutRect {
	return ComputeStackPositions(ctx.StartRect, len(units))
}

type freeformStrategySpec struct{}

func (freeformStrategySpec) Type() string { return "freeform" }

func (freeformStrategySpec) ComputePositions(ctx LayoutContext, units []model.WindowUnit) []model.LayoutRect {
	return ComputeFreeformPositions(ctx.AreaBounds, units, ctx.WinBorderComp)
}

// StrategyFor returns the StrategySpec implementation for a normalized ZoneStrategy.
func StrategyFor(s model.ZoneStrategy) StrategySpec {
	switch s.Type {
	case "grid":
		cfg := model.GridStrategy{Cols: 3, Rows: 2, Gap: 0}
		if s.Grid != nil {
			cfg = *s.Grid
		}
		return gridStrategySpec{cfg: cfg}
	case "cascade":
		cfg := model.CascadeStrategy{OffsetX: cascadeStepPx, OffsetY: cascadeStepPx}
		if s.Cascade != nil {
			cfg = *s.Cascade
		}
		return cascadeStrategySpec{cfg: cfg}
	case "stack":
		return stackStrategySpec{}
	case "freeform":
		return freeformStrategySpec{}
	default:
		cfg := model.TileStrategy{WrapMode: "anchor"}
		if s.Tile != nil {
			cfg = *s.Tile
		}
		return tileStrategySpec{cfg: cfg}
	}
}

// ComputeAlignedPositionsForUnits tiles units with optional MaxPerRow and BreakByProfile row-wrapping.
func ComputeAlignedPositionsForUnits(
	anchorBounds model.Rect,
	units []model.WindowUnit,
	workArea model.Rect,
	gap int,
	winBorderComp bool,
	wrapMode string,
	maxPerRow int,
	breakByProfile bool,
) []model.LayoutRect {
	count := len(units)
	if count <= 0 {
		return nil
	}

	anchor := model.Rect{
		Left:   anchorBounds.Left,
		Top:    anchorBounds.Top,
		Width:  max(200, anchorBounds.Width),
		Height: max(150, anchorBounds.Height),
	}

	results := make([]model.LayoutRect, 0, count)
	results = append(results, model.LayoutRect{Rect: anchor, Overflowed: false})
	if count == 1 {
		return results
	}

	compX, compY := 0, 0
	edgeTolX, edgeTolY := 0, 0
	if winBorderComp {
		compX, compY = 14, 7
		edgeTolX, edgeTolY = 7, 7
	}

	stepX := max(40, anchor.Width+gap-compX)
	stepY := max(40, anchor.Height+gap-compY)

	waWidth := max(200, workArea.Width)
	waHeight := max(150, workArea.Height)

	rightLimit := workArea.Left + waWidth + edgeTolX
	bottomLimit := workArea.Top + waHeight + edgeTolY
	minLeft := workArea.Left - edgeTolX
	minTop := workArea.Top

	rowStartX := anchor.Left
	if wrapMode == "screenLeft" {
		rowStartX = minLeft
	}

	curLeft := anchor.Left
	curTop := anchor.Top
	colInRow := 1
	inOverflow := false
	cascadeIndex := 0

	for i := 1; i < count; i++ {
		if !inOverflow {
			forceNewRow := false
			if maxPerRow > 0 && colInRow >= maxPerRow {
				forceNewRow = true
			}
			if breakByProfile && units[i].ProfileUID != "" && units[i-1].ProfileUID != "" && units[i].ProfileUID != units[i-1].ProfileUID {
				forceNewRow = true
			}

			nextLeft := curLeft + stepX
			nextTop := curTop

			if forceNewRow || nextLeft+anchor.Width > rightLimit {
				nextLeft = rowStartX
				nextTop = curTop + stepY
				colInRow = 1
			} else {
				colInRow++
			}

			if nextTop+anchor.Height > bottomLimit {
				inOverflow = true
			} else {
				results = append(results, model.LayoutRect{
					Rect: model.Rect{
						Left:   nextLeft,
						Top:    nextTop,
						Width:  anchor.Width,
						Height: anchor.Height,
					},
					Overflowed: false,
				})
				curLeft = nextLeft
				curTop = nextTop
				continue
			}
		}

		cascadeIndex++
		availXFromAnchor := max(0, rightLimit-anchor.Width-anchor.Left)
		availYFromAnchor := max(0, bottomLimit-anchor.Height-anchor.Top)
		anchorFitSteps := int(math.Floor(float64(min(availXFromAnchor, availYFromAnchor)) / float64(cascadeStepPx)))

		var left, top int
		if anchorFitSteps >= 1 {
			stepIdx := ((cascadeIndex - 1) % anchorFitSteps) + 1
			offset := cascadeStepPx * stepIdx
			left = anchor.Left + offset
			top = anchor.Top + offset
		} else {
			availXFromMin := max(0, rightLimit-anchor.Width-minLeft)
			availYFromMin := max(0, bottomLimit-anchor.Height-minTop)
			screenFitSteps := max(1, min(availXFromMin, availYFromMin)/cascadeStepPx)
			stepIdx := ((cascadeIndex - 1) % screenFitSteps) + 1
			offset := cascadeStepPx * stepIdx
			left = min(rightLimit-anchor.Width, max(minLeft, minLeft+offset))
			top = min(bottomLimit-anchor.Height, max(minTop, minTop+offset))
		}

		results = append(results, model.LayoutRect{
			Rect: model.Rect{
				Left:   left,
				Top:    top,
				Width:  anchor.Width,
				Height: anchor.Height,
			},
			Overflowed: true,
		})
	}

	return results
}
