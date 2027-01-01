package main

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"regexp"
	"sort"
	"strconv"
)

var filenameDimsRe = regexp.MustCompile(`(?:^|[\.\[\(\s_-])(\d+)[xX](\d+)(?:$|[\.\]\)\s_-])`)

// DetectGridBuiltin decodes an image and estimates grid cell size and offset
// via 1D horizontal/vertical gradient autocorrelation.
func DetectGridBuiltin(imgBytes []byte, filenameHint string) (PredictionResult, error) {
	img, _, err := image.Decode(bytes.NewReader(imgBytes))
	if err != nil {
		return PredictionResult{}, fmt.Errorf("decode image: %w", err)
	}
	bounds := img.Bounds()
	origW := bounds.Dx()
	origH := bounds.Dy()
	if origW <= 0 || origH <= 0 {
		return PredictionResult{}, fmt.Errorf("invalid image dimensions %dx%d", origW, origH)
	}

	// If the filename itself encodes authoritative grid dimensions (e.g. "map.32x18.jpg"
	// or "[22x17]_wild_rapids.jpg"), use those to anchor square cell size cleanly.
	if cols, rows, ok := parseDimsHint(filenameHint, origW, origH); ok {
		cw := maxInt(8, int(math.Round(float64(origW)/float64(cols))))
		ch := maxInt(8, int(math.Round(float64(origH)/float64(rows))))
		vtt := VTTMetadata{
			ImageWidth:  origW,
			ImageHeight: origH,
			CellWidth:   cw,
			CellHeight:  ch,
			CellOffsetX: 0,
			CellOffsetY: 0,
			Columns:     cols,
			Rows:        rows,
			Path:        filenameHint,
		}
		return PredictionResult{
			Backend: "builtin-filename-dims",
			Boxes:   synthesizeBoxesFromVTT(vtt, 0.92),
			VTT:     vtt,
		}, nil
	}

	// Downsample large images to max ~1200px for fast gradient autocorrelation.
	maxDim := 1200
	scale := 1.0
	if origW > maxDim || origH > maxDim {
		scale = float64(maxDim) / float64(maxInt(origW, origH))
	}
	workW := maxInt(32, int(math.Round(float64(origW)*scale)))
	workH := maxInt(32, int(math.Round(float64(origH)*scale)))

	gray := make([]float64, workW*workH)
	for y := 0; y < workH; y++ {
		sy := bounds.Min.Y + int(float64(y)/scale)
		if sy >= bounds.Max.Y {
			sy = bounds.Max.Y - 1
		}
		for x := 0; x < workW; x++ {
			sx := bounds.Min.X + int(float64(x)/scale)
			if sx >= bounds.Max.X {
				sx = bounds.Max.X - 1
			}
			r, g, b, _ := img.At(sx, sy).RGBA()
			gray[y*workW+x] = 0.299*float64(r>>8) + 0.587*float64(g>>8) + 0.114*float64(b>>8)
		}
	}

	// Vertical lines produce strong |dI/dx| averaged along Y.
	gx := make([]float64, workW-1)
	for x := 0; x < workW-1; x++ {
		var sum float64
		for y := 0; y < workH; y++ {
			sum += math.Abs(gray[y*workW+x+1] - gray[y*workW+x])
		}
		gx[x] = sum / float64(workH)
	}

	// Horizontal lines produce strong |dI/dy| averaged along X.
	gy := make([]float64, workH-1)
	for y := 0; y < workH-1; y++ {
		var sum float64
		for x := 0; x < workW; x++ {
			sum += math.Abs(gray[(y+1)*workW+x] - gray[y*workW+x])
		}
		gy[y] = sum / float64(workW)
	}

	minLag := maxInt(12, minInt(workW, workH)/90)
	maxLag := maxInt(minLag+4, minInt(workW, workH)/5)

	px, ox, sx := detectPeriodAndOffset(gx, minLag, maxLag)
	py, oy, sy := detectPeriodAndOffset(gy, minLag, maxLag)

	if px <= 0 || py <= 0 {
		fallback := float64(maxInt(16, minInt(origW, origH)/20)) * scale
		px, py = fallback, fallback
		ox, oy = 0, 0
		sx, sy = 0.2, 0.2
	}

	if math.Abs(px-py)/math.Max(px, py) < 0.12 {
		avg := (px + py) / 2.0
		px, py = avg, avg
	}

	cellW := maxInt(8, int(math.Round(px/scale)))
	cellH := maxInt(8, int(math.Round(py/scale)))
	offX := int(math.Round(ox/scale)) % cellW
	offY := int(math.Round(oy/scale)) % cellH
	cols := maxInt(1, int(math.Round(float64(origW-offX)/float64(cellW))))
	rows := maxInt(1, int(math.Round(float64(origH-offY)/float64(cellH))))
	conf := math.Max(0.15, math.Min(0.99, (sx+sy)/2.0))

	vtt := VTTMetadata{
		ImageWidth:  origW,
		ImageHeight: origH,
		CellWidth:   cellW,
		CellHeight:  cellH,
		CellOffsetX: offX,
		CellOffsetY: offY,
		Columns:     cols,
		Rows:        rows,
		Path:        filenameHint,
	}

	return PredictionResult{
		Backend: "builtin-autocorr",
		Boxes:   synthesizeBoxesFromVTT(vtt, conf),
		VTT:     vtt,
	}, nil
}

func detectPeriodAndOffset(profile []float64, minLag, maxLag int) (float64, float64, float64) {
	n := len(profile)
	if n < minLag*2 {
		return 0, 0, 0
	}
	var mean float64
	for _, v := range profile {
		mean += v
	}
	mean /= float64(n)

	sig := make([]float64, n)
	var energy float64
	for i, v := range profile {
		d := v - mean
		sig[i] = d
		energy += d * d
	}
	if energy <= 1e-9 {
		return 0, 0, 0
	}

	upper := minInt(maxLag, n/2)
	bestLag := 0
	bestScore := -1.0
	for lag := minLag; lag <= upper; lag++ {
		var dot float64
		for i := 0; i < n-lag; i++ {
			dot += sig[i] * sig[i+lag]
		}
		score := dot / energy
		if score > bestScore {
			bestScore = score
			bestLag = lag
		}
	}
	if bestLag <= 0 {
		return 0, 0, 0
	}

	folded := make([]float64, bestLag)
	counts := make([]float64, bestLag)
	for i, v := range profile {
		b := i % bestLag
		folded[b] += v
		counts[b]++
	}
	bestOff := 0
	bestVal := -1.0
	for i := 0; i < bestLag; i++ {
		avg := folded[i] / math.Max(1, counts[i])
		if avg > bestVal {
			bestVal = avg
			bestOff = i
		}
	}

	return float64(bestLag), float64(bestOff), math.Max(0, bestScore)
}

func parseDimsHint(filename string, width, height int) (int, int, bool) {
	if filename == "" {
		return 0, 0, false
	}
	matches := filenameDimsRe.FindAllStringSubmatch(filename, -1)
	if len(matches) == 0 {
		return 0, 0, false
	}
	last := matches[len(matches)-1]
	cols, err1 := strconv.Atoi(last[1])
	rows, err2 := strconv.Atoi(last[2])
	if err1 != nil || err2 != nil || cols < 3 || rows < 3 || cols > 300 || rows > 300 {
		return 0, 0, false
	}

	// Auto-fix swapped RxC vs CxR dimensions if cells look severely stretched.
	origRatio := aspectRatio(float64(width)/float64(cols), float64(height)/float64(rows))
	swapRatio := aspectRatio(float64(width)/float64(rows), float64(height)/float64(cols))
	if origRatio > 1.35 && swapRatio < 1.2 && swapRatio < origRatio {
		cols, rows = rows, cols
	}
	return cols, rows, true
}

func aspectRatio(a, b float64) float64 {
	if a <= 0 || b <= 0 {
		return 999
	}
	if a > b {
		return a / b
	}
	return b / a
}

// EstimateVTTFromBoxes computes normalized VTT grid dimensions from predicted boxes.
func EstimateVTTFromBoxes(width, height int, boxes []PredictedBox, filename string) VTTMetadata {
	if len(boxes) == 0 || width <= 0 || height <= 0 {
		return VTTMetadata{
			ImageWidth:  width,
			ImageHeight: height,
			Path:        filename,
		}
	}

	sorted := append([]PredictedBox(nil), boxes...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Confidence > sorted[j].Confidence
	})
	if len(sorted) > 40 {
		sorted = sorted[:40]
	}

	var widths, heights []float64
	for _, b := range sorted {
		if b.XMax > b.XMin {
			widths = append(widths, (b.XMax-b.XMin)*float64(width))
		}
		if b.YMax > b.YMin {
			heights = append(heights, (b.YMax-b.YMin)*float64(height))
		}
	}
	if len(widths) == 0 || len(heights) == 0 {
		return VTTMetadata{ImageWidth: width, ImageHeight: height, Path: filename}
	}
	sort.Float64s(widths)
	sort.Float64s(heights)
	cw := math.Max(4, widths[len(widths)/2])
	ch := math.Max(4, heights[len(heights)/2])

	var sinX, cosX, sinY, cosY float64
	for _, b := range sorted {
		ax := 2 * math.Pi * math.Mod(b.XMin*float64(width), cw) / cw
		ay := 2 * math.Pi * math.Mod(b.YMin*float64(height), ch) / ch
		sinX += math.Sin(ax)
		cosX += math.Cos(ax)
		sinY += math.Sin(ay)
		cosY += math.Cos(ay)
	}
	angX := math.Atan2(sinX, cosX)
	if angX < 0 {
		angX += 2 * math.Pi
	}
	angY := math.Atan2(sinY, cosY)
	if angY < 0 {
		angY += 2 * math.Pi
	}

	cwInt := maxInt(1, int(math.Round(cw)))
	chInt := maxInt(1, int(math.Round(ch)))
	offX := int(math.Round((angX/(2*math.Pi))*cw)) % cwInt
	offY := int(math.Round((angY/(2*math.Pi))*ch)) % chInt

	return VTTMetadata{
		ImageWidth:  width,
		ImageHeight: height,
		CellWidth:   cwInt,
		CellHeight:  chInt,
		CellOffsetX: offX,
		CellOffsetY: offY,
		Columns:     maxInt(1, int(math.Round(float64(width-offX)/cw))),
		Rows:        maxInt(1, int(math.Round(float64(height-offY)/ch))),
		Path:        filename,
	}
}

func synthesizeBoxesFromVTT(vtt VTTMetadata, confidence float64) []PredictedBox {
	if vtt.ImageWidth <= 0 || vtt.ImageHeight <= 0 || vtt.CellWidth <= 0 || vtt.CellHeight <= 0 {
		return nil
	}
	cols := maxInt(1, vtt.Columns)
	rows := maxInt(1, vtt.Rows)
	stepC := maxInt(1, cols/15)
	stepR := maxInt(1, rows/15)

	var boxes []PredictedBox
	for r := 0; r < rows; r += stepR {
		y1 := float64(vtt.CellOffsetY+r*vtt.CellHeight) / float64(vtt.ImageHeight)
		y2 := math.Min(1.0, float64(vtt.CellOffsetY+(r+1)*vtt.CellHeight)/float64(vtt.ImageHeight))
		if y2 <= y1 {
			continue
		}
		for c := 0; c < cols; c += stepC {
			x1 := float64(vtt.CellOffsetX+c*vtt.CellWidth) / float64(vtt.ImageWidth)
			x2 := math.Min(1.0, float64(vtt.CellOffsetX+(c+1)*vtt.CellWidth)/float64(vtt.ImageWidth))
			if x2 <= x1 {
				continue
			}
			boxes = append(boxes, PredictedBox{
				XMin:        math.Round(x1*1e6) / 1e6,
				XMax:        math.Round(x2*1e6) / 1e6,
				YMin:        math.Round(y1*1e6) / 1e6,
				YMax:        math.Round(y2*1e6) / 1e6,
				Confidence:  confidence,
				DisplayName: "cell",
			})
		}
	}
	return boxes
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
