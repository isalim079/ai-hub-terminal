package main

import (
	"math"
	"strings"
)

const (
	emblemFrames  = 32
	emblemRows    = 14
	hubRadius     = 20.0
	portRadius    = 3.6
	diamondRadius = 8.5
	lineHalfWidth = 0.72
)

type emblemPoint struct{ x, y float64 }

type emblemSegment struct{ start, end emblemPoint }

var hubPorts, hubLinks = func() ([6]emblemPoint, [12]emblemSegment) {
	var ports [6]emblemPoint
	var links [12]emblemSegment
	for i := range ports {
		angle := float64(i) * math.Pi / 3
		uy, ux := math.Sincos(angle)
		ports[i] = emblemPoint{hubRadius * ux, hubRadius * uy}
		// The ray leaves the diamond where |x| + |y| reaches its radius.
		edge := diamondRadius / (math.Abs(ux) + math.Abs(uy))
		links[i] = emblemSegment{
			emblemPoint{edge * ux, edge * uy},
			emblemPoint{(hubRadius - portRadius) * ux, (hubRadius - portRadius) * uy},
		}
	}
	for i, start := range ports {
		end := ports[(i+1)%len(ports)]
		// Adjacent vertices of a regular hexagon are one hub radius apart.
		dx := (end.x - start.x) * portRadius / hubRadius
		dy := (end.y - start.y) * portRadius / hubRadius
		links[len(ports)+i] = emblemSegment{
			emblemPoint{start.x + dx, start.y + dy},
			emblemPoint{end.x - dx, end.y - dy},
		}
	}
	return ports, links
}()

var emblemShades = [...]string{
	"\x1b[38;2;77;91;146m",
	"\x1b[38;2;91;111;172m",
	"\x1b[38;2;109;137;200m",
	"\x1b[38;2;128;163;226m",
	"\x1b[38;2;154;188;248m",
	"\x1b[38;2;192;218;255m",
}

func emblemDot(x, y float64) bool {
	if x*x+y*y <= 1.3*1.3 || math.Abs(math.Abs(x)+math.Abs(y)-diamondRadius) <= lineHalfWidth*math.Sqrt2 {
		return true
	}
	for _, port := range hubPorts {
		if math.Abs(math.Hypot(x-port.x, y-port.y)-portRadius) <= lineHalfWidth {
			return true
		}
	}
	for _, link := range hubLinks {
		dx, dy := link.end.x-link.start.x, link.end.y-link.start.y
		px, py := x-link.start.x, y-link.start.y
		t := min(1, max(0, (px*dx+py*dy)/(dx*dx+dy*dy)))
		ex, ey := px-t*dx, py-t*dy
		if ex*ex+ey*ey <= lineHalfWidth*lineHalfWidth {
			return true
		}
	}
	return false
}

func emblem(maxCols, maxRows int, cellAspect float64, step int) ([]string, int) {
	if cellAspect <= 0 {
		cellAspect = 0.5
	}
	// Use the same physical scale on both axes so circles stay round.
	rim := portRadius + lineHalfWidth
	logoWidth := 2 * (hubRadius + rim)
	logoHeight := math.Sqrt(3)*hubRadius + 2*rim
	ratio := logoWidth / logoHeight / cellAspect
	rows := min(maxRows, emblemRows, int(float64(maxCols)/ratio))
	if rows < 6 {
		return nil, 0
	}
	cols := min(maxCols, int(math.Round(float64(rows)*ratio)))
	unitsPerRow := max(logoHeight/float64(rows), logoWidth/(float64(cols)*cellAspect))
	unitsPerCol := unitsPerRow * cellAspect
	lines := make([]string, rows)
	bits := [4][2]rune{{1, 8}, {2, 16}, {4, 32}, {64, 128}}
	phase := 2 * math.Pi * float64(step) / emblemFrames
	for row := range lines {
		var line strings.Builder
		lastShade := -1
		for col := 0; col < cols; col++ {
			var glyph rune
			for dy, pair := range bits {
				y := (float64(row) + float64(dy+1)/5 - float64(rows)/2) * unitsPerRow
				for dx, bit := range pair {
					x := (float64(col) + (float64(dx)+0.5)/2 - float64(cols)/2) * unitsPerCol
					if emblemDot(x, y) {
						glyph |= bit
					}
				}
			}
			if glyph == 0 {
				line.WriteByte(' ')
				continue
			}
			x := (float64(col)+0.5)/float64(cols)*2 - 1
			y := (float64(row)+0.5)/float64(rows)*2 - 1
			radius := math.Hypot(x, y)
			sweep := math.Pow((1+math.Cos(math.Atan2(y, x)-phase))/2, 5)
			pulse := math.Pow((1+math.Cos(radius*5.5-2*phase))/2, 5)
			shade := int(math.Round(3.5*sweep + 1.5*pulse))
			if shade != lastShade {
				line.WriteString(emblemShades[shade])
				lastShade = shade
			}
			line.WriteRune(0x2800 + glyph)
		}
		lines[row] = line.String()
	}
	return lines, cols
}
