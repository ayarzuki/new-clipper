// Package facecam finds a streamer's webcam overlay so clips can show the
// gameplay on top and the streamer's face below. A facecam is a face that
// stays in the same place across the whole video; game characters move.
// Face detection uses pigo (MIT, pure Go) with its bundled facefinder cascade.
package facecam

import (
	"context"
	_ "embed"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"

	pigo "github.com/esimov/pigo/core"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/media"
)

type Box = media.Box

// PanelAspect is the bottom panel's width/height (1080x840).
const PanelAspect = 1080.0 / float64(media.SplitBottomH)

// Detection is one face in source-video pixels.
type Detection struct {
	X, Y, Size float64
	Q          float32
}

const (
	minQuality   = 20
	minFrames    = 3
	needFraction = 0.6
	samples      = 12
	sampleWidth  = 640
	// The crop is 3 face-widths wide (head and shoulders) with the face
	// 42% from its top.
	boxFaces = 3.0
	faceRow  = 0.42
)

func median(v []float64) float64 {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	return s[len(s)/2]
}

// dominant returns the positions of the face that appears in the same spot
// (within half a face) in the most frames.
func dominant(frames [][]Detection) (bestX, bestY, bestS []float64) {
	for _, fr := range frames {
		for _, cand := range fr {
			if cand.Q < minQuality {
				continue
			}
			var xs, ys, ss []float64
			for _, other := range frames {
				best, bestD := Detection{}, math.Inf(1)
				for _, d := range other {
					ratio := d.Size / cand.Size
					dist := math.Hypot(d.X-cand.X, d.Y-cand.Y)
					if d.Q >= minQuality && ratio > 0.7 && ratio < 1.43 && dist <= 0.5*cand.Size && dist < bestD {
						best, bestD = d, dist
					}
				}
				if !math.IsInf(bestD, 1) {
					xs, ys, ss = append(xs, best.X), append(ys, best.Y), append(ss, best.Size)
				}
			}
			if len(xs) > len(bestX) {
				bestX, bestY, bestS = xs, ys, ss
			}
		}
	}
	return bestX, bestY, bestS
}

// boxSize is the crop size for a face: head and shoulders, panel aspect,
// never larger than the frame.
func boxSize(face float64, frameW, frameH int) (w, h float64) {
	w = boxFaces * face
	h = w / PanelAspect
	if w > float64(frameW) {
		w, h = float64(frameW), float64(frameW)/PanelAspect
	}
	if h > float64(frameH) {
		h, w = float64(frameH), float64(frameH)*PanelAspect
	}
	return w, h
}

// boxAt places a w x h crop around a face centre, inside the frame, on even pixels.
func boxAt(cx, cy, w, h float64, frameW, frameH int) (int, int) {
	x := math.Min(math.Max(cx-w/2, 0), float64(frameW)-w)
	y := math.Min(math.Max(cy-faceRow*h, 0), float64(frameH)-h)
	return int(x) &^ 1, int(y) &^ 1
}

// Locate picks the face that appears in the same spot in most frames and
// returns a crop box around it with the bottom panel's aspect ratio.
func Locate(frames [][]Detection, frameW, frameH int) (Box, bool) {
	if len(frames) < minFrames {
		return Box{}, false
	}
	need := max(minFrames, int(math.Ceil(needFraction*float64(len(frames)))))
	xs, ys, ss := dominant(frames)
	if len(xs) < need {
		return Box{}, false
	}
	w, h := boxSize(median(ss), frameW, frameH)
	x, y := boxAt(median(xs), median(ys), w, h, frameW, frameH)
	return Box{X: x, Y: y, W: int(w) &^ 1, H: int(h) &^ 1}, true
}

//go:embed facefinder
var cascade []byte

var (
	once       sync.Once
	classifier *pigo.Pigo
	loadErr    error
)

func load() (*pigo.Pigo, error) {
	once.Do(func() { classifier, loadErr = pigo.NewPigo().Unpack(cascade) })
	return classifier, loadErr
}

// Detect samples frames across the video and locates a static facecam.
func Detect(ctx context.Context, r media.Runner, video string, duration float64, srcW, srcH int) (Box, bool, error) {
	cls, err := load()
	if err != nil || srcW <= 0 || srcH <= 0 || duration <= 0 {
		return Box{}, false, err
	}
	w := sampleWidth
	h := int(math.Round(float64(w)*float64(srcH)/float64(srcW))) &^ 1
	scale := float64(srcW) / float64(w)
	var frames [][]Detection
	scaleFrame := func(pix []byte) []Detection {
		params := pigo.CascadeParams{MinSize: 20, MaxSize: h, ShiftFactor: 0.1, ScaleFactor: 1.1,
			ImageParams: pigo.ImageParams{Pixels: pix, Rows: h, Cols: w, Dim: w}}
		var fr []Detection
		for _, d := range cls.ClusterDetections(cls.RunCascade(params, 0.0), 0.2) {
			fr = append(fr, Detection{X: float64(d.Col) * scale, Y: float64(d.Row) * scale, Size: float64(d.Scale) * scale, Q: d.Q})
		}
		return fr
	}
	for i := 0; i < samples; i++ {
		t := duration * (0.05 + 0.9*float64(i)/float64(samples-1))
		pix, err := r.GrayFrame(ctx, video, t, w, h)
		if err != nil {
			if ctx.Err() != nil {
				return Box{}, false, ctx.Err()
			}
			continue
		}
		frames = append(frames, scaleFrame(pix))
	}
	box, ok := Locate(frames, srcW, srcH)
	return box, ok, nil
}

func parseNums(s string) ([]float64, error) {
	parts := strings.Split(s, ",")
	if len(parts) != 4 {
		return nil, apperr.New(apperr.BadInput, "--facecam must be x,y,w,h (pixels, or fractions of the frame), got %q", s)
	}
	out := make([]float64, 4)
	for i, p := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil || v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, apperr.New(apperr.BadInput, "--facecam must be four non-negative numbers, got %q", s)
		}
		out[i] = v
	}
	return out, nil
}

// ValidSyntax checks a --facecam value before the source size is known.
func ValidSyntax(s string) error {
	_, err := parseNums(s)
	return err
}

// ParseBox reads "x,y,w,h" in pixels, or as fractions of the frame when all
// four values are at most 1.
func ParseBox(s string, frameW, frameH int) (Box, error) {
	v, err := parseNums(s)
	if err != nil {
		return Box{}, err
	}
	if v[0] <= 1 && v[1] <= 1 && v[2] <= 1 && v[3] <= 1 {
		v[0], v[2] = v[0]*float64(frameW), v[2]*float64(frameW)
		v[1], v[3] = v[1]*float64(frameH), v[3]*float64(frameH)
	}
	b := Box{X: int(v[0]) &^ 1, Y: int(v[1]) &^ 1, W: int(v[2]) &^ 1, H: int(v[3]) &^ 1}
	if b.W <= 0 || b.H <= 0 || b.X+b.W > frameW || b.Y+b.H > frameH {
		return Box{}, apperr.New(apperr.BadInput, "--facecam %q is outside the %dx%d video", s, frameW, frameH)
	}
	return b, nil
}
