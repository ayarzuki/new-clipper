package facecam

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"

	pigo "github.com/esimov/pigo/core"

	"github.com/ayarzuki/new-clipper/internal/media"
)

// Keyframe is the facecam crop's top-left corner at T seconds into a clip.
type Keyframe struct {
	T    float64 `json:"t"`
	X, Y int
}

// Track is a facecam crop of fixed size that follows the streamer's face.
type Track struct {
	W    int        `json:"w"`
	H    int        `json:"h"`
	Keys []Keyframe `json:"keys"`
}

type Pos struct{ X, Y int }

const (
	trackNeed     = 0.3 // the face must be seen in 30% of a clip's seconds
	trackReach    = 1.0 // a face moves at most one face-size per sample
	smoothRadius  = 2   // centred moving average over 5 samples
	deadZoneFaces = 0.2 // ignore moves smaller than 20% of a face
)

// BuildTrack follows the clip's steady face through frames sampled every
// step seconds. Brief gaps hold the last position; small jitter is ignored
// (dead zone); real moves become smooth pans between keyframes.
func BuildTrack(frames [][]Detection, step float64, frameW, frameH int) (Track, bool) {
	n := len(frames)
	xs, ys, ss := dominant(frames)
	if n == 0 || len(xs) < max(2, int(math.Ceil(trackNeed*float64(n)))) {
		return Track{}, false
	}
	size := median(ss)
	prevX, prevY := median(xs), median(ys)
	type pt struct {
		x, y float64
		ok   bool
	}
	valid := func(d Detection) bool {
		ratio := d.Size / size
		return d.Q >= minQuality && ratio > 0.7 && ratio < 1.43
	}
	// confirmed: a far face counts only if the next sample sees it too, so a
	// big move (or a moved facecam) is followed but a game face that flashes
	// by for one frame is not.
	confirmed := func(i int, d Detection) bool {
		if i+1 >= n {
			return false
		}
		for _, e := range frames[i+1] {
			if valid(e) && math.Hypot(e.X-d.X, e.Y-d.Y) <= trackReach*size {
				return true
			}
		}
		return false
	}
	pts := make([]pt, n)
	for i, fr := range frames {
		bestD := math.Inf(1)
		var best Detection
		for _, d := range fr {
			if dist := math.Hypot(d.X-prevX, d.Y-prevY); valid(d) && dist < bestD {
				best, bestD = d, dist
			}
		}
		if !math.IsInf(bestD, 1) && (bestD <= trackReach*size || confirmed(i, best)) {
			pts[i] = pt{best.X, best.Y, true}
			prevX, prevY = best.X, best.Y
		}
	}
	first := -1
	for i := range pts {
		if pts[i].ok {
			first = i
			break
		}
	}
	if first < 0 {
		return Track{}, false
	}
	for i := range pts {
		switch {
		case i < first:
			pts[i] = pts[first]
		case !pts[i].ok:
			pts[i] = pts[i-1]
		}
	}
	smooth := make([]pt, n)
	for i := range pts {
		var sx, sy float64
		cnt := 0
		for k := max(0, i-smoothRadius); k <= min(n-1, i+smoothRadius); k++ {
			sx, sy, cnt = sx+pts[k].x, sy+pts[k].y, cnt+1
		}
		smooth[i] = pt{sx / float64(cnt), sy / float64(cnt), true}
	}
	dz := deadZoneFaces * size
	held := make([]pt, n)
	held[0] = smooth[0]
	for i := 1; i < n; i++ {
		held[i] = held[i-1]
		if math.Hypot(smooth[i].x-held[i-1].x, smooth[i].y-held[i-1].y) >= dz {
			held[i] = smooth[i]
		}
	}
	w, h := boxSize(size, frameW, frameH)
	tr := Track{W: int(w) &^ 1, H: int(h) &^ 1}
	all := make([]Keyframe, n)
	for i, p := range held {
		x, y := boxAt(p.x, p.y, w, h, frameW, frameH)
		all[i] = Keyframe{T: float64(i) * step, X: x, Y: y}
	}
	same := func(a, b Keyframe) bool { return a.X == b.X && a.Y == b.Y }
	for i, k := range all {
		if i == 0 || (!same(k, all[i-1]) || (i+1 < n && !same(k, all[i+1]))) {
			tr.Keys = append(tr.Keys, k)
		}
	}
	if len(tr.Keys) > 1 && same(tr.Keys[len(tr.Keys)-1], tr.Keys[0]) {
		allSame := true
		for _, k := range tr.Keys {
			allSame = allSame && same(k, tr.Keys[0])
		}
		if allSame {
			tr.Keys = tr.Keys[:1]
		}
	}
	return tr, true
}

// At is the crop's top-left corner at t seconds (linear between keyframes).
func (t Track) At(s float64) Pos {
	k := t.Keys
	if len(k) == 0 {
		return Pos{}
	}
	if s <= k[0].T || len(k) == 1 {
		return Pos{k[0].X, k[0].Y}
	}
	for i := 0; i+1 < len(k); i++ {
		if s < k[i+1].T {
			f := (s - k[i].T) / (k[i+1].T - k[i].T)
			return Pos{int(math.Round(float64(k[i].X) + f*float64(k[i+1].X-k[i].X))),
				int(math.Round(float64(k[i].Y) + f*float64(k[i+1].Y-k[i].Y)))}
		}
	}
	last := k[len(k)-1]
	return Pos{last.X, last.Y}
}

// expr writes a piecewise-linear function of t as a flat sum of clipped
// ramps (no nesting): v0 + sum(slope_i * clip(t - t_i, 0, dt_i)).
func expr(keys []Keyframe, coord func(Keyframe) int) string {
	var b strings.Builder
	b.WriteString(strconv.Itoa(coord(keys[0])))
	for i := 0; i+1 < len(keys); i++ {
		dv := coord(keys[i+1]) - coord(keys[i])
		dt := keys[i+1].T - keys[i].T
		if dv == 0 || dt <= 0 {
			continue
		}
		sign, slope := "+", float64(dv)/dt
		if slope < 0 {
			sign, slope = "-", -slope
		}
		fmt.Fprintf(&b, "%s%.3f*clip(t-%.3f,0,%.3f)", sign, slope, keys[i].T, dt)
	}
	return b.String()
}

// Expr is the track as an ffmpeg crop with time-dependent x and y.
func (t Track) Expr() media.CropExpr {
	return media.CropExpr{W: t.W, H: t.H,
		X: expr(t.Keys, func(k Keyframe) int { return k.X }),
		Y: expr(t.Keys, func(k Keyframe) int { return k.Y })}
}

// TrackClip samples one frame per second of [start, start+dur) and follows
// the streamer's face through it.
func TrackClip(ctx context.Context, r media.Runner, video string, start, dur float64, srcW, srcH int) (Track, bool, error) {
	cls, err := load()
	if err != nil || srcW <= 0 || srcH <= 0 || dur <= 0 {
		return Track{}, false, err
	}
	w := sampleWidth
	h := int(math.Round(float64(w)*float64(srcH)/float64(srcW))) &^ 1
	scale := float64(srcW) / float64(w)
	pix, err := r.GrayFrames(ctx, video, start, dur, 1, w, h)
	if err != nil {
		return Track{}, false, err
	}
	frames := make([][]Detection, len(pix))
	for i, p := range pix {
		params := pigo.CascadeParams{MinSize: 20, MaxSize: h, ShiftFactor: 0.1, ScaleFactor: 1.1,
			ImageParams: pigo.ImageParams{Pixels: p, Rows: h, Cols: w, Dim: w}}
		for _, d := range cls.ClusterDetections(cls.RunCascade(params, 0.0), 0.2) {
			frames[i] = append(frames[i], Detection{X: float64(d.Col) * scale, Y: float64(d.Row) * scale, Size: float64(d.Scale) * scale, Q: d.Q})
		}
	}
	tr, ok := BuildTrack(frames, 1, srcW, srcH)
	return tr, ok, nil
}
