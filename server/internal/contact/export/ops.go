package export

import (
	"image/color"

	"github.com/tdewolff/canvas"
)

// opKind enumerates the primitive drawing operations recorded by the layout
// pass. PDF pages and PNG bands both replay the same ops under a shifted view,
// which keeps every format on one geometry engine.
type opKind int

const (
	opRect opKind = iota
	opRoundRect
	opLine
	opText
	opCircle
)

type op struct {
	kind opKind
	x, y float64 // top-left in mm (Canvas CartesianIV: y grows downward)
	w, h float64
	r    float64    // corner radius for opRoundRect / radius for opCircle
	col  color.RGBA // fill (or stroke for opLine)
	sw   float64    // stroke width for opLine
	text *canvas.Text
	ty   float64 // text top in mm
}

// replay draws every op whose vertical extent intersects [top, bottom] onto
// the context. The context is expected to have its view already shifted so
// document y=top maps to page/band y=0.
func replay(ctx *canvas.Context, ops []op, theme Theme, top, bottom float64) {
	for i := range ops {
		o := &ops[i]
		if bottom > 0 && !o.visible(top, bottom) {
			continue
		}
		switch o.kind {
		case opRect:
			ctx.SetFillColor(theme.canvasColor(o.col))
			ctx.SetStrokeColor(canvas.Transparent)
			ctx.DrawPath(o.x, o.y, canvas.Rectangle(o.w, o.h))
		case opRoundRect:
			ctx.SetFillColor(theme.canvasColor(o.col))
			ctx.SetStrokeColor(canvas.Transparent)
			ctx.DrawPath(o.x, o.y, canvas.RoundedRectangle(o.w, o.h, o.r))
		case opCircle:
			ctx.SetFillColor(theme.canvasColor(o.col))
			ctx.SetStrokeColor(canvas.Transparent)
			ctx.DrawPath(o.x, o.y, canvas.Circle(o.r))
		case opLine:
			ctx.SetStrokeColor(theme.canvasColor(o.col))
			ctx.SetStrokeWidth(o.sw)
			ctx.DrawPath(o.x, o.y, canvas.Line(o.w, 0))
		case opText:
			ctx.DrawText(o.x, o.ty, o.text)
		}
	}
}

func (o *op) visible(top, bottom float64) bool {
	switch o.kind {
	case opText:
		if o.text == nil {
			return false
		}
		y0 := o.ty
		y1 := o.ty + o.text.Height
		return y1 >= top && y0 <= bottom
	case opLine:
		return o.y >= top-1 && o.y <= bottom+1
	default:
		return o.y+o.h >= top && o.y <= bottom
	}
}

func (o *op) bottom() float64 {
	switch o.kind {
	case opText:
		if o.text != nil {
			return o.ty + o.text.Height
		}
		return o.ty
	case opLine:
		return o.y
	default:
		return o.y + o.h
	}
}
