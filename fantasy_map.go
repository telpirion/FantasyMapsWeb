package main

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"math"
	"time"
)

// VTTMetadata represents the Fantasy Maps VTT grid specification.
type VTTMetadata struct {
	ImageWidth  int    `json:"imageWidth"`
	ImageHeight int    `json:"imageHeight"`
	CellWidth   int    `json:"cellWidth"`
	CellHeight  int    `json:"cellHeight"`
	CellOffsetX int    `json:"cellOffsetX"`
	CellOffsetY int    `json:"cellOffsetY"`
	Columns     int    `json:"columns"`
	Rows        int    `json:"rows"`
	Path        string `json:"path,omitempty"`
}

// PredictedBox is a normalized bounding box in [0, 1] coordinates.
type PredictedBox struct {
	XMin        float64 `json:"xMin"`
	XMax        float64 `json:"xMax"`
	YMin        float64 `json:"yMin"`
	YMax        float64 `json:"yMax"`
	Confidence  float64 `json:"confidence"`
	DisplayName string  `json:"displayName"`
}

// PredictionResult encapsulates raw box predictions plus normalized VTT grid data.
type PredictionResult struct {
	Backend string         `json:"backend"`
	Boxes   []PredictedBox `json:"bboxes"`
	VTT     VTTMetadata    `json:"vtt"`
}

// FantasyMap stores metadata for a battlemap stored locally or in GCP.
type FantasyMap struct {
	ID                 string               `json:"id"`
	Filename           string               `json:"filename"`
	Title              string               `json:"title"`
	ImageURL           string               `json:"imageUrl"`
	GcsURI             string               `json:"gcsUri,omitempty"`
	Source             string               `json:"source"`
	Backend            string               `json:"backend"`
	UserID             string               `json:"userId,omitempty"`
	VTT                VTTMetadata          `json:"vtt"`
	PredictedBBoxes    []PredictedBox       `json:"predictedBBoxes,omitempty"`
	IncludedInTraining bool                 `json:"includedInTraining"`
	ManuallyLabeled    bool                 `json:"manuallyLabeled"`
	NeedsSharding      bool                 `json:"needsSharding"`
	AnnotationMode     string               `json:"annotationMode,omitempty"`
	TrainingBBoxCount  int                  `json:"trainingBBoxCount,omitempty"`
	TrainingUpdatedAt  *time.Time           `json:"trainingUpdatedAt,omitempty"`
	CreatedAt          time.Time            `json:"createdAt"`
}

// TrainingAnnotation matches the Vertex AI Image Object Detection JSONL schema.
type TrainingAnnotation struct {
	DisplayName string  `json:"displayName"`
	XMin        float64 `json:"xMin"`
	XMax        float64 `json:"xMax"`
	YMin        float64 `json:"yMin"`
	YMax        float64 `json:"yMax"`
}

// VertexTrainingRow is one line of a Vertex AI AutoML object detection JSONL manifest.
type VertexTrainingRow struct {
	ImageGcsURI            string               `json:"imageGcsUri"`
	BoundingBoxAnnotations []TrainingAnnotation `json:"boundingBoxAnnotations"`
}

// TrainingDocument captures a manually labeled image + gridlines converted into training data.
type TrainingDocument struct {
	ID                     string               `json:"id"`
	Filename               string               `json:"filename"`
	ImageGcsURI            string               `json:"imageGcsUri"`
	AnnotationMode         string               `json:"annotationMode"`
	NeedsSharding          bool                 `json:"needsSharding"`
	VTT                    VTTMetadata          `json:"vtt"`
	BoundingBoxAnnotations []TrainingAnnotation `json:"boundingBoxAnnotations"`
	IncludedAt             time.Time            `json:"includedAt"`
}

// VertexRow returns the Vertex AI JSONL representation of this training document.
func (d TrainingDocument) VertexRow() VertexTrainingRow {
	return VertexTrainingRow{
		ImageGcsURI:            d.ImageGcsURI,
		BoundingBoxAnnotations: d.BoundingBoxAnnotations,
	}
}

// BuildTrainingAnnotations converts manually labeled VTT gridlines into normalized
// [0.0, 1.0] bounding box annotations using exact floating-point cell spacing.
// Returns (annotations, needsSharding).
func BuildTrainingAnnotations(vtt VTTMetadata, mode string, includeEdges bool) ([]TrainingAnnotation, bool) {
	if vtt.ImageWidth <= 0 || vtt.ImageHeight <= 0 || vtt.CellWidth <= 0 || vtt.CellHeight <= 0 {
		return nil, false
	}

	w := float64(vtt.ImageWidth)
	h := float64(vtt.ImageHeight)
	ox := float64(maxInt(0, vtt.CellOffsetX))
	oy := float64(maxInt(0, vtt.CellOffsetY))
	cw := float64(vtt.CellWidth)
	ch := float64(vtt.CellHeight)

	cols := vtt.Columns
	if cols <= 0 {
		cols = maxInt(1, int(math.Round((w-ox)/cw)))
	}
	rows := vtt.Rows
	if rows <= 0 {
		rows = maxInt(1, int(math.Round((h-oy)/ch)))
	}

	if mode == "lines" {
		var anns []TrainingAnnotation
		for c := 1; c < cols; c++ {
			x := ox + float64(c)*cw
			if x <= 1 || x >= w-1 {
				continue
			}
			anns = append(anns, TrainingAnnotation{
				DisplayName: "vline",
				XMin:        clamp01((x - 1.0) / w),
				XMax:        clamp01((x + 1.0) / w),
				YMin:        0.0,
				YMax:        1.0,
			})
		}
		for r := 1; r < rows; r++ {
			y := oy + float64(r)*ch
			if y <= 1 || y >= h-1 {
				continue
			}
			anns = append(anns, TrainingAnnotation{
				DisplayName: "hline",
				XMin:        0.0,
				XMax:        1.0,
				YMin:        clamp01((y - 1.0) / h),
				YMax:        clamp01((y + 1.0) / h),
			})
		}
		return anns, len(anns) > 500
	}

	// Default "cell" mode (consistent with fantasy-maps-lib extract.compute_bboxes)
	needsSharding := (cols * rows) > 500
	colStart, colEnd := 1, cols-1
	rowStart, rowEnd := 1, rows-1
	if includeEdges || cols <= 2 || rows <= 2 {
		colStart, colEnd = 0, cols
		rowStart, rowEnd = 0, rows
	}

	var anns []TrainingAnnotation
	for r := rowStart; r < rowEnd; r++ {
		yMin := clamp01((oy + float64(r)*ch - 1.0) / h)
		yMax := clamp01((oy + float64(r+1)*ch + 1.0) / h)
		if yMax <= yMin {
			continue
		}
		for c := colStart; c < colEnd; c++ {
			xMin := clamp01((ox + float64(c)*cw - 1.0) / w)
			xMax := clamp01((ox + float64(c+1)*cw + 1.0) / w)
			if xMax <= xMin {
				continue
			}
			anns = append(anns, TrainingAnnotation{
				DisplayName: "cell",
				XMin:        math.Round(xMin*1e6) / 1e6,
				XMax:        math.Round(xMax*1e6) / 1e6,
				YMin:        math.Round(yMin*1e6) / 1e6,
				YMax:        math.Round(yMax*1e6) / 1e6,
			})
		}
	}
	return anns, needsSharding
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// UniversalVTT matches the .dd2vtt specification (FoundryVTT, Roll20, Owlbear Rodeo).
type UniversalVTT struct {
	Format     float64             `json:"format"`
	Resolution UniversalVTTRes     `json:"resolution"`
	LineOfSite [][]UniversalVTTPt  `json:"line_of_sight"`
	Portals    []any               `json:"portals"`
	Lights     []any               `json:"lights"`
	Environment UniversalVTTEnv    `json:"environment"`
	Image      string              `json:"image"`
}

type UniversalVTTPt struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type UniversalVTTRes struct {
	MapOrigin     UniversalVTTPt `json:"map_origin"`
	MapSize       UniversalVTTPt `json:"map_size"`
	PixelsPerGrid int            `json:"pixels_per_grid"`
}

type UniversalVTTEnv struct {
	BakedLighting bool   `json:"baked_lighting"`
	AmbientLight  string `json:"ambient_light"`
}

// BuildUniversalVTT converts a map and its raw image bytes into a .dd2vtt document.
func BuildUniversalVTT(m FantasyMap, imageBytes []byte) UniversalVTT {
	ppg := m.VTT.CellWidth
	if ppg <= 0 {
		ppg = 70
	}
	cols := m.VTT.Columns
	if cols <= 0 && m.VTT.ImageWidth > 0 {
		cols = int(math.Round(float64(m.VTT.ImageWidth) / float64(ppg)))
	}
	rows := m.VTT.Rows
	if rows <= 0 && m.VTT.ImageHeight > 0 {
		cellH := m.VTT.CellHeight
		if cellH <= 0 {
			cellH = ppg
		}
		rows = int(math.Round(float64(m.VTT.ImageHeight) / float64(cellH)))
	}

	originX := 0.0
	originY := 0.0
	if m.VTT.CellWidth > 0 {
		originX = float64(m.VTT.CellOffsetX) / float64(m.VTT.CellWidth)
	}
	if m.VTT.CellHeight > 0 {
		originY = float64(m.VTT.CellOffsetY) / float64(m.VTT.CellHeight)
	}

	return UniversalVTT{
		Format: 0.3,
		Resolution: UniversalVTTRes{
			MapOrigin:     UniversalVTTPt{X: originX, Y: originY},
			MapSize:       UniversalVTTPt{X: float64(cols), Y: float64(rows)},
			PixelsPerGrid: ppg,
		},
		LineOfSite: [][]UniversalVTTPt{},
		Portals:    []any{},
		Lights:     []any{},
		Environment: UniversalVTTEnv{
			BakedLighting: false,
			AmbientLight:  "ffffffff",
		},
		Image: base64.StdEncoding.EncodeToString(imageBytes),
	}
}

// GetDocumentID computes a deterministic SHA-1 hex identifier for image bytes.
func GetDocumentID(fileBytes []byte) string {
	sum := sha1.Sum(fileBytes)
	return hex.EncodeToString(sum[:])
}
