package main

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Consider both alignment and abutment, independently on each axis.
// Always start from the unsnapped drag origin so moving away releases a snap.
func snapPinPosition(pos, size mygo.Point, others []mygo.Rectangle, area mygo.Rectangle, reach int) mygo.Point {
	if reach <= 0 {
		return pos
	}
	best := pos
	dx, dy := reach+1, reach+1
	consider := func(v, target int, out, distance *int) {
		d := max(v-target, target-v)
		if d < *distance {
			*out, *distance = target, d
		}
	}
	consider(pos.X, area.X, &best.X, &dx)
	consider(pos.X, area.X+area.Width-size.X, &best.X, &dx)
	consider(pos.Y, area.Y, &best.Y, &dy)
	consider(pos.Y, area.Y+area.Height-size.Y, &best.Y, &dy)
	for _, b := range others {
		for _, x := range []int{b.X, b.X + b.Width} {
			consider(pos.X, x, &best.X, &dx)
			consider(pos.X, x-size.X, &best.X, &dx)
		}
		for _, y := range []int{b.Y, b.Y + b.Height} {
			consider(pos.Y, y, &best.Y, &dy)
			consider(pos.Y, y-size.Y, &best.Y, &dy)
		}
	}
	return best
}

func pinReach(mods ui.Modifiers) int {
	if mods&ui.Alt != 0 {
		return 0
	}
	return snapReach
}

func (p *pin) beginMove() {
	p.dragging = true
	if p.a != nil {
		p.dragFrom = p.a.cursorPoint()
	}
	if p.win != nil && mygo.App.IsReady() {
		p.at0.X, p.at0.Y = p.win.Position()
	}
}

func (p *pin) move(mods ui.Modifiers) {
	cur := p.a.cursorPoint()
	pos := mygo.Point{X: p.at0.X + cur.X - p.dragFrom.X, Y: p.at0.Y + cur.Y - p.dragFrom.Y}
	if reach := pinReach(mods); reach > 0 {
		var others []mygo.Rectangle
		for _, q := range p.a.pins {
			if q != p && !q.hidden && q.win.IsVisible() {
				others = append(others, q.win.Bounds())
			}
		}
		b := p.win.Bounds()
		pos = snapPinPosition(pos, mygo.Point{X: b.Width, Y: b.Height}, others, mygo.Screen.DisplayNearestPoint(cur).WorkArea, reach)
	}
	p.win.SetPosition(pos.X, pos.Y)
	p.syncToolbar()
}

func (p *pin) endMove(cancel bool) {
	if cancel && p.dragging && p.win != nil && mygo.App.IsReady() {
		p.win.SetPosition(p.at0.X, p.at0.Y)
		p.syncToolbar()
	}
	p.dragging = false
	p.updateHover()
}
